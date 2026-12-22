package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"uuid"

	"top1/internal/models"
	"top1/internal/repo"
	"top1/internal/services/flutterwave"
)

// processVirtualAccountFunding credits a verified bank transfer into a user's
// NGN static virtual account. Each reusable account can receive many deposits;
// idempotency is keyed by the provider transaction id and by the deposit's
// ledger transaction key.
func (s *FlutterwaveWebhookService) processVirtualAccountFunding(
	ctx context.Context,
	event *models.FlutterwaveWebhookEvent,
	account *models.FlutterwaveVirtualAccount,
	verification *flutterwave.TransactionVerification,
	status string,
	providerTxID string,
) (flutterwaveEventResult, error) {
	if account.Status != models.FlutterwaveVirtualAccountStatusActive {
		return flutterwaveEventResult{
			status:  models.FlutterwaveWebhookStatusIgnored,
			outcome: models.FlutterwaveOutcomeVirtualAccountNotActive,
		}, nil
	}

	accountCurrency := strings.ToUpper(strings.TrimSpace(account.Currency))
	verifiedCurrency := strings.ToUpper(strings.TrimSpace(verification.Currency))
	if accountCurrency != verifiedCurrency {
		return flutterwaveEventResult{}, fmt.Errorf(
			"%w: currency %s does not match virtual account currency %s",
			ErrFlutterwavePaymentMismatch,
			verifiedCurrency,
			accountCurrency,
		)
	}

	if status != "successful" {
		return flutterwaveEventResult{
			status:  models.FlutterwaveWebhookStatusProcessed,
			outcome: models.FlutterwaveOutcomePaymentFailed,
		}, nil
	}

	var providerReference *string
	if reference := strings.TrimSpace(verification.FlwRef); reference != "" {
		providerReference = &reference
	}

	deposit, _, err := s.payments.GetOrCreateVirtualAccountDeposit(
		ctx,
		&models.FlutterwaveVirtualAccountDeposit{
			VirtualAccountID:      account.ID,
			UserID:                account.UserID,
			Provider:              account.Provider,
			ProviderTransactionID: providerTxID,
			ProviderReference:     providerReference,
			TxRef:                 account.TxRef,
			Currency:              accountCurrency,
			AmountMinor:           verification.AmountMinor,
		},
	)
	if err != nil {
		if errors.Is(err, repo.ErrVirtualAccountDepositMismatch) {
			return flutterwaveEventResult{}, fmt.Errorf(
				"%w: %v",
				ErrFlutterwavePaymentMismatch,
				err,
			)
		}
		return flutterwaveEventResult{}, fmt.Errorf("record virtual account deposit: %w", err)
	}

	if deposit.Status == models.FlutterwaveVirtualAccountDepositStatusSucceeded {
		return flutterwaveEventResult{
			status:  models.FlutterwaveWebhookStatusProcessed,
			outcome: models.FlutterwaveOutcomeAlreadySucceeded,
		}, nil
	}

	if _, err := s.ledgerRepo.EnsureUserWallets(ctx, deposit.UserID); err != nil {
		return flutterwaveEventResult{}, fmt.Errorf("ensure user wallets: %w", err)
	}
	pendingAccountID, availableAccountID, err := s.ledgerRepo.GetWalletAccountIDs(
		ctx,
		deposit.UserID,
		deposit.Currency,
	)
	if err != nil {
		return flutterwaveEventResult{}, fmt.Errorf("get pending wallet account: %w", err)
	}

	clearingAccount, err := s.ledgerService.EnsureAccount(
		ctx,
		repo.ProviderClearingAccountKey(models.PaymentProviderFlutterwave, deposit.Currency),
		models.LedgerAccountTypeProviderClearing,
		deposit.Currency,
		nil,
		nil,
	)
	if err != nil {
		return flutterwaveEventResult{}, fmt.Errorf("ensure provider clearing account: %w", err)
	}

	metadata := map[string]any{
		"provider":                models.PaymentProviderFlutterwave,
		"source":                  "virtual_account_deposit",
		"virtual_account_id":      account.ID.String(),
		"deposit_id":              deposit.ID.String(),
		"tx_ref":                  deposit.TxRef,
		"provider_transaction_id": providerTxID,
		"provider_reference":      verification.FlwRef,
		"provider_status":         status,
		"payment_type":            verification.PaymentType,
		"payment_method":          verification.PaymentType,
		"webhook_event_id":        event.ID.String(),
	}
	ledgerKey := "flutterwave:virtual_account_deposit:" + deposit.ID.String()
	transaction, _, err := s.ledgerService.Post(ctx, PostingRequest{
		IdempotencyKey: ledgerKey,
		Description:    "Flutterwave virtual account deposit " + deposit.TxRef,
		Currency:       deposit.Currency,
		Metadata:       metadata,
		Entries: []PostingEntry{
			{
				AccountID:   clearingAccount.ID,
				Direction:   models.LedgerDirectionDebit,
				AmountMinor: deposit.AmountMinor,
			},
			{
				AccountID:   pendingAccountID,
				Direction:   models.LedgerDirectionCredit,
				AmountMinor: deposit.AmountMinor,
			},
		},
	})
	if err != nil {
		s.markVirtualAccountDepositFailed(deposit.ID, flutterwaveErrorText(err))
		return flutterwaveEventResult{}, fmt.Errorf(
			"post flutterwave virtual account deposit to ledger: %w",
			err,
		)
	}

	if _, _, err := s.ledgerService.Post(ctx, PostingRequest{
		IdempotencyKey: "flutterwave:settle:deposit:" + deposit.ID.String(),
		Description:    "Settle Flutterwave virtual account deposit " + deposit.TxRef,
		Currency:       deposit.Currency,
		Metadata: map[string]any{
			"provider":                     models.PaymentProviderFlutterwave,
			"source":                       "virtual_account_deposit_settlement",
			"virtual_account_id":           account.ID.String(),
			"deposit_id":                   deposit.ID.String(),
			"tx_ref":                       deposit.TxRef,
			"provider_transaction_id":      providerTxID,
			"provider_reference":           verification.FlwRef,
			"payment_type":                 verification.PaymentType,
			"payment_method":               verification.PaymentType,
			"credit_ledger_transaction_id": transaction.ID.String(),
			"webhook_event_id":             event.ID.String(),
		},
		Entries: []PostingEntry{
			{
				AccountID:   pendingAccountID,
				Direction:   models.LedgerDirectionDebit,
				AmountMinor: deposit.AmountMinor,
			},
			{
				AccountID:   availableAccountID,
				Direction:   models.LedgerDirectionCredit,
				AmountMinor: deposit.AmountMinor,
			},
		},
	}); err != nil {
		return flutterwaveEventResult{}, fmt.Errorf(
			"settle flutterwave virtual account deposit to available wallet: %w",
			err,
		)
	}

	if _, err := s.payments.MarkVirtualAccountDepositSucceeded(
		ctx,
		deposit.ID,
		transaction.ID,
	); err != nil {
		return flutterwaveEventResult{}, fmt.Errorf(
			"mark virtual account deposit succeeded: %w",
			err,
		)
	}

	return flutterwaveEventResult{
		status:  models.FlutterwaveWebhookStatusProcessed,
		outcome: models.FlutterwaveOutcomeCredited,
	}, nil
}

func (s *FlutterwaveWebhookService) markVirtualAccountDepositFailed(
	id uuid.UUID,
	failureReason string,
) {
	failCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.payments.MarkVirtualAccountDepositFailed(
		failCtx,
		id,
		failureReason,
	); err != nil {
		slog.Error("flutterwave_webhook.mark_deposit_failed_error",
			"deposit_id", id.String(),
			"error", err,
		)
	}
}
