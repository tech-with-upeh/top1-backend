package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"top1/internal/models"
	"top1/internal/repo"
	"top1/internal/services/flutterwave"

	"github.com/jackc/pgx/v5/pgxpool"
)

func createProvisioningVirtualAccountTest(
	t *testing.T,
	ctx context.Context,
	h *flutterwaveTestHarness,
	userID uuid.UUID,
) *models.FlutterwaveVirtualAccount {
	t.Helper()

	key, err := parsePaymentsEncryptionKey(testPaymentsEncryptionKeyHex())
	if err != nil {
		t.Fatalf("parse test payments key: %v", err)
	}
	encrypted, err := encryptPaymentIdentity("12345678901", key)
	if err != nil {
		t.Fatalf("encrypt test identity: %v", err)
	}

	account, claimed, err := h.payments.ClaimVirtualAccountProvisioning(
		ctx,
		repo.ClaimVirtualAccountProvisioningParams{
			UserID:            userID,
			TxRef:             "top1-va-" + userID.String(),
			IdentityType:      models.FlutterwaveVirtualAccountIdentityBVN,
			IdentityEncrypted: encrypted,
		},
	)
	if err != nil {
		t.Fatalf("claim test virtual account: %v", err)
	}
	if !claimed {
		t.Fatalf("test virtual account was not claimed: %+v", account)
	}
	return account
}

func createActiveVirtualAccountTest(
	t *testing.T,
	ctx context.Context,
	h *flutterwaveTestHarness,
	userID uuid.UUID,
) *models.FlutterwaveVirtualAccount {
	t.Helper()

	claimed := createProvisioningVirtualAccountTest(t, ctx, h, userID)
	active, err := h.payments.MarkVirtualAccountActive(
		ctx,
		claimed.ID,
		"0123456789",
		"WEMA BANK",
		"ORD-"+uuid.New().String(),
		"FLW-"+uuid.New().String(),
	)
	if err != nil {
		t.Fatalf("activate test virtual account: %v", err)
	}
	return active
}

func virtualAccountVerification(
	account *models.FlutterwaveVirtualAccount,
	transactionID int64,
	amountMinor int64,
	status string,
) *flutterwave.TransactionVerification {
	return &flutterwave.TransactionVerification{
		ID:          transactionID,
		TxRef:       account.TxRef,
		FlwRef:      fmt.Sprintf("FLW-VA-%d", transactionID),
		Status:      status,
		Currency:    account.Currency,
		AmountMinor: amountMinor,
		PaymentType: "bank_transfer",
	}
}

func countVirtualAccountDepositsForTransaction(
	t *testing.T,
	pool *pgxpool.Pool,
	providerTransactionID string,
) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var count int
	if err := pool.QueryRow(
		ctx,
		`SELECT count(*) FROM flutterwave_virtual_account_deposits
		 WHERE provider = 'flutterwave' AND provider_transaction_id = $1`,
		providerTransactionID,
	).Scan(&count); err != nil {
		t.Fatalf("count virtual account deposits: %v", err)
	}
	return count
}

func TestIntegrationFlutterwaveVirtualAccountFundingCreditsOnceAndReusesAccount(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	h := newFlutterwaveHarness(t)

	userID := createLedgerTestUser(t, pool)
	account := createActiveVirtualAccountTest(t, ctx, h, userID)
	const amount int64 = 25075
	transactionID := flutterwaveTestTransactionID()
	providerTxID := fmt.Sprintf("%d", transactionID)
	clearingStart := clearingBalanceStart(t, ctx, h, models.CurrencyNGN)

	h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
		if id != transactionID {
			return nil, flutterwave.ErrNotFound
		}
		return virtualAccountVerification(account, transactionID, amount, "successful"), nil
	})

	payload := flutterwaveChargePayload(
		t, transactionID, account.TxRef, "successful", "NGN", "va-credit-one",
	)
	outcome, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash")
	if err != nil || outcome != models.FlutterwaveOutcomeQueued {
		t.Fatalf("HandleWebhook = %q, %v", outcome, err)
	}
	queued := h.enqueuer.queued()
	if len(queued) != 1 {
		t.Fatalf("queued = %+v", queued)
	}
	eventID := queued[0].eventID

	if err := h.service.ProcessWebhook(ctx, eventID); err != nil {
		t.Fatalf("ProcessWebhook: %v", err)
	}
	event := getWebhookEvent(t, ctx, h, eventID)
	if event.Status != models.FlutterwaveWebhookStatusProcessed ||
		event.Outcome == nil ||
		*event.Outcome != models.FlutterwaveOutcomeCredited ||
		event.Attempts != 1 ||
		event.LastError != nil {
		t.Fatalf("credited event = %+v", event)
	}

	deposit, err := h.payments.GetVirtualAccountDepositByProviderTransaction(
		ctx,
		models.PaymentProviderFlutterwave,
		providerTxID,
	)
	if err != nil {
		t.Fatalf("load deposit: %v", err)
	}
	if deposit.VirtualAccountID != account.ID ||
		deposit.UserID != userID ||
		deposit.ProviderTransactionID != providerTxID ||
		deposit.ProviderReference == nil ||
		*deposit.ProviderReference != fmt.Sprintf("FLW-VA-%d", transactionID) ||
		deposit.TxRef != account.TxRef ||
		deposit.Currency != models.CurrencyNGN ||
		deposit.AmountMinor != amount ||
		deposit.Status != models.FlutterwaveVirtualAccountDepositStatusSucceeded ||
		deposit.LedgerTransactionID == nil ||
		deposit.SucceededAt == nil ||
		deposit.FailureReason != nil {
		t.Fatalf("deposit = %+v", deposit)
	}

	assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, amount)

	clearing, err := h.ledgerService.EnsureAccount(
		ctx,
		repo.ProviderClearingAccountKey(models.PaymentProviderFlutterwave, models.CurrencyNGN),
		models.LedgerAccountTypeProviderClearing,
		models.CurrencyNGN,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("ensure clearing account: %v", err)
	}
	if got := accountBalance(t, pool, clearing.ID); got != clearingStart+amount {
		t.Fatalf("clearing balance = %d, want %d", got, clearingStart+amount)
	}

	ledgerKey := "flutterwave:virtual_account_deposit:" + deposit.ID.String()
	if got := countLedgerTransactionsForKey(t, pool, ledgerKey); got != 1 {
		t.Fatalf("ledger transactions for deposit key = %d, want 1", got)
	}

	transactions, err := h.ledgerService.WalletTransactions(
		ctx, userID.String(), models.CurrencyNGN, 20, 0,
	)
	if err != nil {
		t.Fatalf("WalletTransactions: %v", err)
	}
	if len(transactions.Transactions) != 1 {
		t.Fatalf("wallet transactions = %d, want 1", len(transactions.Transactions))
	}
	entry := transactions.Transactions[0]
	if entry.AmountMinor != amount ||
		entry.Direction != models.LedgerDirectionCredit ||
		entry.WalletBucket != models.WalletBucketAvailable ||
		entry.Status != "settled" ||
		entry.Type != "virtual_account_deposit" ||
		!strings.Contains(entry.Description, account.TxRef) {
		t.Fatalf("wallet entry = %+v", entry)
	}

	// Re-running the completed event is a no-op.
	if err := h.service.ProcessWebhook(ctx, eventID); err != nil {
		t.Fatalf("repeat ProcessWebhook: %v", err)
	}
	assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, amount)

	// A second distinct delivery for the same provider transaction resolves to
	// the already-succeeded deposit and does not credit again.
	secondPayload := flutterwaveChargePayload(
		t, transactionID, account.TxRef, "successful", "NGN", "va-credit-duplicate",
	)
	if outcome, err := h.service.HandleWebhook(ctx, secondPayload, "test-webhook-hash"); err != nil ||
		outcome != models.FlutterwaveOutcomeQueued {
		t.Fatalf("second HandleWebhook = %q, %v", outcome, err)
	}
	queued = h.enqueuer.queued()
	if len(queued) != 2 {
		t.Fatalf("queued after second delivery = %+v", queued)
	}
	if err := h.service.ProcessWebhook(ctx, queued[1].eventID); err != nil {
		t.Fatalf("ProcessWebhook second delivery: %v", err)
	}
	secondEvent := getWebhookEvent(t, ctx, h, queued[1].eventID)
	if secondEvent.Status != models.FlutterwaveWebhookStatusProcessed ||
		secondEvent.Outcome == nil ||
		*secondEvent.Outcome != models.FlutterwaveOutcomeAlreadySucceeded {
		t.Fatalf("second delivery event = %+v", secondEvent)
	}
	if got := countVirtualAccountDepositsForTransaction(t, pool, providerTxID); got != 1 {
		t.Fatalf("deposits for provider transaction = %d, want 1", got)
	}
	if got := countLedgerTransactionsForKey(t, pool, ledgerKey); got != 1 {
		t.Fatalf("ledger transactions after duplicate delivery = %d, want 1", got)
	}
	assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, amount)

	// The static account is reusable: a different provider transaction on the
	// same account creates its own deposit and credits the pending wallet.
	const secondAmount int64 = 1200
	secondTransactionID := flutterwaveTestTransactionID()
	h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
		switch id {
		case transactionID:
			return virtualAccountVerification(account, transactionID, amount, "successful"), nil
		case secondTransactionID:
			return virtualAccountVerification(account, secondTransactionID, secondAmount, "successful"), nil
		default:
			return nil, flutterwave.ErrNotFound
		}
	})
	thirdPayload := flutterwaveChargePayload(
		t, secondTransactionID, account.TxRef, "successful", "NGN", "va-credit-second-transfer",
	)
	if outcome, err := h.service.HandleWebhook(ctx, thirdPayload, "test-webhook-hash"); err != nil ||
		outcome != models.FlutterwaveOutcomeQueued {
		t.Fatalf("third HandleWebhook = %q, %v", outcome, err)
	}
	queued = h.enqueuer.queued()
	if err := h.service.ProcessWebhook(ctx, queued[2].eventID); err != nil {
		t.Fatalf("ProcessWebhook second transfer: %v", err)
	}
	secondDeposit, err := h.payments.GetVirtualAccountDepositByProviderTransaction(
		ctx,
		models.PaymentProviderFlutterwave,
		fmt.Sprintf("%d", secondTransactionID),
	)
	if err != nil {
		t.Fatalf("load second deposit: %v", err)
	}
	if secondDeposit.ID == deposit.ID ||
		secondDeposit.VirtualAccountID != account.ID ||
		secondDeposit.AmountMinor != secondAmount ||
		secondDeposit.Status != models.FlutterwaveVirtualAccountDepositStatusSucceeded {
		t.Fatalf("second deposit = %+v", secondDeposit)
	}
	assertWalletBalance(
		t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, amount+secondAmount,
	)
	if got := accountBalance(t, pool, clearing.ID); got != clearingStart+amount+secondAmount {
		t.Fatalf("clearing balance after second transfer = %d, want %d",
			got, clearingStart+amount+secondAmount)
	}
	if got := countLedgerTransactionsForKey(
		t,
		pool,
		"flutterwave:virtual_account_deposit:"+secondDeposit.ID.String(),
	); got != 1 {
		t.Fatalf("second deposit ledger transactions = %d, want 1", got)
	}
}

func TestIntegrationFlutterwaveVirtualAccountFundingRetriesAndRejections(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()

	t.Run("pending then successful retry credits once", func(t *testing.T) {
		h := newFlutterwaveHarness(t)
		userID := createLedgerTestUser(t, pool)
		account := createActiveVirtualAccountTest(t, ctx, h, userID)
		const amount int64 = 9100
		transactionID := flutterwaveTestTransactionID()
		h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
			return virtualAccountVerification(account, transactionID, amount, "pending"), nil
		})

		payload := flutterwaveChargePayload(
			t, transactionID, account.TxRef, "pending", "NGN", "va-pending",
		)
		if _, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash"); err != nil {
			t.Fatalf("HandleWebhook: %v", err)
		}
		eventID := h.enqueuer.queued()[0].eventID
		if err := h.service.ProcessWebhook(ctx, eventID); !errors.Is(err, ErrFlutterwavePaymentPending) {
			t.Fatalf("pending error = %v, want ErrFlutterwavePaymentPending", err)
		}
		event := getWebhookEvent(t, ctx, h, eventID)
		if event.Status != models.FlutterwaveWebhookStatusFailed || event.Attempts != 1 {
			t.Fatalf("pending event = %+v", event)
		}
		if _, err := h.payments.GetVirtualAccountDepositByProviderTransaction(
			ctx, models.PaymentProviderFlutterwave, fmt.Sprintf("%d", transactionID),
		); !errors.Is(err, repo.ErrVirtualAccountDepositNotFound) {
			t.Fatalf("pending payment created deposit: %v", err)
		}
		assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, 0)

		h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
			return virtualAccountVerification(account, transactionID, amount, "successful"), nil
		})
		if err := h.service.ProcessWebhook(ctx, eventID); err != nil {
			t.Fatalf("retry ProcessWebhook: %v", err)
		}
		event = getWebhookEvent(t, ctx, h, eventID)
		if event.Status != models.FlutterwaveWebhookStatusProcessed ||
			event.Attempts != 2 ||
			event.Outcome == nil ||
			*event.Outcome != models.FlutterwaveOutcomeCredited {
			t.Fatalf("settled event = %+v", event)
		}
		assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, amount)
		deposit, err := h.payments.GetVirtualAccountDepositByProviderTransaction(
			ctx, models.PaymentProviderFlutterwave, fmt.Sprintf("%d", transactionID),
		)
		if err != nil || deposit.Status != models.FlutterwaveVirtualAccountDepositStatusSucceeded {
			t.Fatalf("deposit after retry = %+v, %v", deposit, err)
		}
		if got := countLedgerTransactionsForKey(
			t, pool, "flutterwave:virtual_account_deposit:"+deposit.ID.String(),
		); got != 1 {
			t.Fatalf("deposit ledger transactions = %d, want 1", got)
		}
	})

	t.Run("currency mismatch fails event then retries without credit", func(t *testing.T) {
		h := newFlutterwaveHarness(t)
		userID := createLedgerTestUser(t, pool)
		account := createActiveVirtualAccountTest(t, ctx, h, userID)
		const amount int64 = 7700
		transactionID := flutterwaveTestTransactionID()
		clearingStart := clearingBalanceStart(t, ctx, h, models.CurrencyNGN)
		h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
			verification := virtualAccountVerification(account, transactionID, amount, "successful")
			verification.Currency = "USD"
			return verification, nil
		})

		payload := flutterwaveChargePayload(
			t, transactionID, account.TxRef, "successful", "USD", "va-currency-mismatch",
		)
		if _, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash"); err != nil {
			t.Fatalf("HandleWebhook: %v", err)
		}
		eventID := h.enqueuer.queued()[0].eventID
		if err := h.service.ProcessWebhook(ctx, eventID); !errors.Is(err, ErrFlutterwavePaymentMismatch) {
			t.Fatalf("currency mismatch error = %v, want ErrFlutterwavePaymentMismatch", err)
		}
		event := getWebhookEvent(t, ctx, h, eventID)
		if event.Status != models.FlutterwaveWebhookStatusFailed || event.Attempts != 1 {
			t.Fatalf("currency mismatch event = %+v", event)
		}
		if _, err := h.payments.GetVirtualAccountDepositByProviderTransaction(
			ctx, models.PaymentProviderFlutterwave, fmt.Sprintf("%d", transactionID),
		); !errors.Is(err, repo.ErrVirtualAccountDepositNotFound) {
			t.Fatalf("currency mismatch created deposit: %v", err)
		}
		assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, 0)

		h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
			return virtualAccountVerification(account, transactionID, amount, "successful"), nil
		})
		if err := h.service.ProcessWebhook(ctx, eventID); err != nil {
			t.Fatalf("retry ProcessWebhook: %v", err)
		}
		event = getWebhookEvent(t, ctx, h, eventID)
		if event.Status != models.FlutterwaveWebhookStatusProcessed ||
			event.Attempts != 2 ||
			event.Outcome == nil ||
			*event.Outcome != models.FlutterwaveOutcomeCredited {
			t.Fatalf("retried event = %+v", event)
		}
		assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, amount)
		clearing, err := h.ledgerService.EnsureAccount(
			ctx,
			repo.ProviderClearingAccountKey(models.PaymentProviderFlutterwave, models.CurrencyNGN),
			models.LedgerAccountTypeProviderClearing,
			models.CurrencyNGN,
			nil,
			nil,
		)
		if err != nil {
			t.Fatalf("ensure clearing account: %v", err)
		}
		if got := accountBalance(t, pool, clearing.ID); got != clearingStart+amount {
			t.Fatalf("clearing balance = %d, want %d", got, clearingStart+amount)
		}
	})

	t.Run("inactive virtual account is ignored", func(t *testing.T) {
		h := newFlutterwaveHarness(t)
		userID := createLedgerTestUser(t, pool)
		account := createProvisioningVirtualAccountTest(t, ctx, h, userID)
		transactionID := flutterwaveTestTransactionID()
		h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
			return virtualAccountVerification(account, transactionID, 5000, "successful"), nil
		})

		payload := flutterwaveChargePayload(
			t, transactionID, account.TxRef, "successful", "NGN", "va-inactive",
		)
		if _, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash"); err != nil {
			t.Fatalf("HandleWebhook: %v", err)
		}
		eventID := h.enqueuer.queued()[0].eventID
		if err := h.service.ProcessWebhook(ctx, eventID); err != nil {
			t.Fatalf("ProcessWebhook inactive account: %v", err)
		}
		event := getWebhookEvent(t, ctx, h, eventID)
		if event.Status != models.FlutterwaveWebhookStatusIgnored ||
			event.Outcome == nil ||
			*event.Outcome != models.FlutterwaveOutcomeVirtualAccountNotActive {
			t.Fatalf("inactive account event = %+v", event)
		}
		if got := countVirtualAccountDepositsForTransaction(t, pool, fmt.Sprintf("%d", transactionID)); got != 0 {
			t.Fatalf("inactive account deposits = %d, want 0", got)
		}
		assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, 0)
	})

	t.Run("failed verification is processed without credit", func(t *testing.T) {
		h := newFlutterwaveHarness(t)
		userID := createLedgerTestUser(t, pool)
		account := createActiveVirtualAccountTest(t, ctx, h, userID)
		transactionID := flutterwaveTestTransactionID()
		h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
			return virtualAccountVerification(account, transactionID, 6000, "failed"), nil
		})

		payload := flutterwaveChargePayload(
			t, transactionID, account.TxRef, "failed", "NGN", "va-failed",
		)
		if _, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash"); err != nil {
			t.Fatalf("HandleWebhook: %v", err)
		}
		eventID := h.enqueuer.queued()[0].eventID
		if err := h.service.ProcessWebhook(ctx, eventID); err != nil {
			t.Fatalf("ProcessWebhook failed verification: %v", err)
		}
		event := getWebhookEvent(t, ctx, h, eventID)
		if event.Status != models.FlutterwaveWebhookStatusProcessed ||
			event.Outcome == nil ||
			*event.Outcome != models.FlutterwaveOutcomePaymentFailed {
			t.Fatalf("failed verification event = %+v", event)
		}
		if got := countVirtualAccountDepositsForTransaction(t, pool, fmt.Sprintf("%d", transactionID)); got != 0 {
			t.Fatalf("failed payment deposits = %d, want 0", got)
		}
		assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, 0)
	})

	t.Run("existing deposit mismatch rejects provider transaction", func(t *testing.T) {
		h := newFlutterwaveHarness(t)
		userID := createLedgerTestUser(t, pool)
		account := createActiveVirtualAccountTest(t, ctx, h, userID)
		const recordedAmount int64 = 10000
		transactionID := flutterwaveTestTransactionID()
		providerTxID := fmt.Sprintf("%d", transactionID)

		deposit, created, err := h.payments.GetOrCreateVirtualAccountDeposit(
			ctx,
			&models.FlutterwaveVirtualAccountDeposit{
				VirtualAccountID:      account.ID,
				UserID:                userID,
				Provider:              models.PaymentProviderFlutterwave,
				ProviderTransactionID: providerTxID,
				TxRef:                 account.TxRef,
				Currency:              models.CurrencyNGN,
				AmountMinor:           recordedAmount,
			},
		)
		if err != nil || !created {
			t.Fatalf("seed deposit = %+v, created %v, err %v", deposit, created, err)
		}

		h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
			return virtualAccountVerification(account, transactionID, recordedAmount+1, "successful"), nil
		})
		payload := flutterwaveChargePayload(
			t, transactionID, account.TxRef, "successful", "NGN", "va-deposit-mismatch",
		)
		if _, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash"); err != nil {
			t.Fatalf("HandleWebhook: %v", err)
		}
		eventID := h.enqueuer.queued()[0].eventID
		if err := h.service.ProcessWebhook(ctx, eventID); !errors.Is(err, ErrFlutterwavePaymentMismatch) {
			t.Fatalf("deposit mismatch error = %v, want ErrFlutterwavePaymentMismatch", err)
		}
		event := getWebhookEvent(t, ctx, h, eventID)
		if event.Status != models.FlutterwaveWebhookStatusFailed {
			t.Fatalf("deposit mismatch event = %+v", event)
		}
		assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, 0)
		ledgerKey := "flutterwave:virtual_account_deposit:" + deposit.ID.String()
		if got := countLedgerTransactionsForKey(t, pool, ledgerKey); got != 0 {
			t.Fatalf("mismatched deposit ledger transactions = %d, want 0", got)
		}
		loaded, err := h.payments.GetVirtualAccountDepositByProviderTransaction(
			ctx, models.PaymentProviderFlutterwave, providerTxID,
		)
		if err != nil {
			t.Fatalf("reload seeded deposit: %v", err)
		}
		if loaded.Status != models.FlutterwaveVirtualAccountDepositStatusPending ||
			loaded.AmountMinor != recordedAmount ||
			loaded.LedgerTransactionID != nil {
			t.Fatalf("seeded deposit changed after mismatch: %+v", loaded)
		}
	})

	t.Run("provider transaction already tied to another account is rejected", func(t *testing.T) {
		h := newFlutterwaveHarness(t)
		firstUserID := createLedgerTestUser(t, pool)
		secondUserID := createLedgerTestUser(t, pool)
		firstAccount := createActiveVirtualAccountTest(t, ctx, h, firstUserID)
		secondAccount := createActiveVirtualAccountTest(t, ctx, h, secondUserID)
		transactionID := flutterwaveTestTransactionID()
		providerTxID := fmt.Sprintf("%d", transactionID)

		seed, created, err := h.payments.GetOrCreateVirtualAccountDeposit(
			ctx,
			&models.FlutterwaveVirtualAccountDeposit{
				VirtualAccountID:      firstAccount.ID,
				UserID:                firstUserID,
				Provider:              models.PaymentProviderFlutterwave,
				ProviderTransactionID: providerTxID,
				TxRef:                 firstAccount.TxRef,
				Currency:              models.CurrencyNGN,
				AmountMinor:           4000,
			},
		)
		if err != nil || !created {
			t.Fatalf("seed deposit = %+v, created %v, err %v", seed, created, err)
		}

		h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
			return virtualAccountVerification(secondAccount, transactionID, 4000, "successful"), nil
		})
		payload := flutterwaveChargePayload(
			t, transactionID, secondAccount.TxRef, "successful", "NGN", "va-cross-account",
		)
		if _, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash"); err != nil {
			t.Fatalf("HandleWebhook: %v", err)
		}
		eventID := h.enqueuer.queued()[0].eventID
		if err := h.service.ProcessWebhook(ctx, eventID); !errors.Is(err, ErrFlutterwavePaymentMismatch) {
			t.Fatalf("cross-account deposit error = %v, want ErrFlutterwavePaymentMismatch", err)
		}
		assertWalletBalance(t, ctx, h.ledgerService, firstUserID, models.CurrencyNGN, 0, 0)
		assertWalletBalance(t, ctx, h.ledgerService, secondUserID, models.CurrencyNGN, 0, 0)
		if got := countVirtualAccountDepositsForTransaction(t, pool, providerTxID); got != 1 {
			t.Fatalf("cross-account deposits = %d, want 1", got)
		}
		loaded, err := h.payments.GetVirtualAccountDepositByProviderTransaction(
			ctx, models.PaymentProviderFlutterwave, providerTxID,
		)
		if err != nil || loaded.VirtualAccountID != firstAccount.ID {
			t.Fatalf("seeded deposit after cross-account event = %+v, %v", loaded, err)
		}
	})
}

func TestIntegrationFlutterwaveVirtualAccountConcurrentProcessingCreditsOnce(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	h := newFlutterwaveHarness(t)

	userID := createLedgerTestUser(t, pool)
	account := createActiveVirtualAccountTest(t, ctx, h, userID)
	const amount int64 = 45000
	transactionID := flutterwaveTestTransactionID()
	providerTxID := fmt.Sprintf("%d", transactionID)
	clearingStart := clearingBalanceStart(t, ctx, h, models.CurrencyNGN)

	h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
		if id != transactionID {
			return nil, flutterwave.ErrNotFound
		}
		return virtualAccountVerification(account, transactionID, amount, "successful"), nil
	})

	firstPayload := flutterwaveChargePayload(
		t, transactionID, account.TxRef, "successful", "NGN", "va-concurrent-one",
	)
	secondPayload := flutterwaveChargePayload(
		t, transactionID, account.TxRef, "successful", "NGN", "va-concurrent-two",
	)
	for _, payload := range [][]byte{firstPayload, secondPayload} {
		if _, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash"); err != nil {
			t.Fatalf("HandleWebhook: %v", err)
		}
	}
	queued := h.enqueuer.queued()
	if len(queued) != 2 {
		t.Fatalf("queued = %+v, want 2", queued)
	}

	eventIDs := []string{queued[0].eventID, queued[0].eventID, queued[1].eventID}
	errs := make([]error, len(eventIDs))
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i, eventID := range eventIDs {
		wg.Add(1)
		go func(index int, id string) {
			defer wg.Done()
			<-start
			errs[index] = h.service.ProcessWebhook(ctx, id)
		}(i, eventID)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent ProcessWebhook[%d] error: %v", i, err)
		}
	}

	assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, amount)
	if got := countVirtualAccountDepositsForTransaction(t, pool, providerTxID); got != 1 {
		t.Fatalf("deposits after concurrent processing = %d, want 1", got)
	}
	deposit, err := h.payments.GetVirtualAccountDepositByProviderTransaction(
		ctx, models.PaymentProviderFlutterwave, providerTxID,
	)
	if err != nil {
		t.Fatalf("load deposit: %v", err)
	}
	if deposit.Status != models.FlutterwaveVirtualAccountDepositStatusSucceeded ||
		deposit.LedgerTransactionID == nil ||
		deposit.SucceededAt == nil {
		t.Fatalf("deposit after concurrency = %+v", deposit)
	}
	if got := countLedgerTransactionsForKey(
		t, pool, "flutterwave:virtual_account_deposit:"+deposit.ID.String(),
	); got != 1 {
		t.Fatalf("deposit ledger transactions after concurrency = %d, want 1", got)
	}
	clearing, err := h.ledgerService.EnsureAccount(
		ctx,
		repo.ProviderClearingAccountKey(models.PaymentProviderFlutterwave, models.CurrencyNGN),
		models.LedgerAccountTypeProviderClearing,
		models.CurrencyNGN,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("ensure clearing account: %v", err)
	}
	if got := accountBalance(t, pool, clearing.ID); got != clearingStart+amount {
		t.Fatalf("clearing balance after concurrency = %d, want %d", got, clearingStart+amount)
	}

	for _, eventID := range []string{queued[0].eventID, queued[1].eventID} {
		event := getWebhookEvent(t, ctx, h, eventID)
		if event.Status != models.FlutterwaveWebhookStatusProcessed ||
			event.Outcome == nil ||
			(*event.Outcome != models.FlutterwaveOutcomeCredited &&
				*event.Outcome != models.FlutterwaveOutcomeAlreadySucceeded) {
			t.Fatalf("event %s after concurrency = %+v", eventID, event)
		}
	}
}
