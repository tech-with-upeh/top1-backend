package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"uuid"

	"top1/internal/models"
)

const maxWalletTransactionMetadataKeys = 24

var walletTransactionSafeMetadataKeys = []string{
	"source",
	"provider",
	"payment_type",
	"payment_method",
	"provider_status",
	"tx_ref",
	"provider_transaction_id",
	"provider_reference",
	"intent_id",
	"deposit_id",
	"virtual_account_id",
	"campaign_id",
	"award_id",
	"payout_id",
	"corridor",
	"credit_ledger_transaction_id",
	"provider_fee_minor",
	"provider_fee_currency",
	"conversion_id",
	"source_currency",
	"source_amount_minor",
	"destination_currency",
	"destination_type",
	"destination_amount_minor",
	"conversion_amount_minor",
	"conversion_fee_minor",
	"conversion_fee_currency",
}

// WalletTransaction returns one owner-visible ledger transaction with its
// wallet entries and settlement state.
func (s *LedgerService) WalletTransaction(
	ctx context.Context,
	userID string,
	transactionID string,
) (*models.WalletTransactionDetail, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	parsedUserID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, ErrLedgerInvalidUserID
	}
	parsedTransactionID, err := uuid.Parse(strings.TrimSpace(transactionID))
	if err != nil {
		return nil, ErrLedgerInvalidTransactionID
	}

	return s.walletTransactionDetail(ctx, parsedUserID, parsedTransactionID)
}

func (s *LedgerService) walletTransactionDetail(
	ctx context.Context,
	userID uuid.UUID,
	transactionID uuid.UUID,
) (*models.WalletTransactionDetail, error) {
	transaction, err := s.ledgerRepo.GetTransactionWithEntries(ctx, transactionID)
	if err != nil {
		if errors.Is(err, ErrLedgerTransactionNotFound) {
			return nil, ErrLedgerTransactionNotFound
		}
		return nil, err
	}

	if _, err := s.ledgerRepo.EnsureUserWallets(ctx, userID); err != nil {
		return nil, err
	}
	pendingAccountID, availableAccountID, err := s.ledgerRepo.GetWalletAccountIDs(
		ctx,
		userID,
		transaction.Currency,
	)
	if err != nil {
		if errors.Is(err, ErrLedgerWalletNotFound) {
			return nil, ErrLedgerTransactionNotFound
		}
		return nil, err
	}

	entries := make([]models.WalletTransactionEntry, 0, len(transaction.Entries))
	var (
		totalCredit  int64
		totalDebit   int64
		hasAvailable bool
		hasPending   bool
	)
	for _, entry := range transaction.Entries {
		bucket := ""
		switch entry.AccountID {
		case pendingAccountID:
			bucket = models.WalletBucketPending
			hasPending = true
		case availableAccountID:
			bucket = models.WalletBucketAvailable
			hasAvailable = true
		default:
			continue
		}
		entries = append(entries, models.WalletTransactionEntry{
			ID:           entry.ID,
			WalletBucket: bucket,
			Direction:    entry.Direction,
			AmountMinor:  entry.AmountMinor,
			CreatedAt:    entry.CreatedAt,
		})
		if entry.Direction == models.LedgerDirectionCredit {
			totalCredit += entry.AmountMinor
		} else {
			totalDebit += entry.AmountMinor
		}
	}
	if len(entries) == 0 {
		return nil, ErrLedgerTransactionNotFound
	}

	metadataMap := decodeWalletMetadata(transaction.Metadata)
	entryType := metadataStringValue(metadataMap, "source")
	if entryType == "" {
		entryType = walletTypeFromIdempotencyKey(transaction.IdempotencyKey)
	}
	paymentMethod := metadataStringValue(metadataMap, "payment_method", "payment_type")
	provider := metadataStringValue(metadataMap, "provider")
	providerTxID := metadataStringValue(metadataMap, "provider_transaction_id")
	providerRef := metadataStringValue(metadataMap, "provider_reference")
	txRef := metadataStringValue(metadataMap, "tx_ref")
	reference := firstNonEmptyValue(
		txRef,
		providerRef,
		providerTxID,
		metadataStringValue(metadataMap, "campaign_id"),
		metadataStringValue(metadataMap, "award_id"),
		metadataStringValue(metadataMap, "payout_id"),
		metadataStringValue(metadataMap, "deposit_id"),
		metadataStringValue(metadataMap, "intent_id"),
	)

	direction := models.LedgerDirectionDebit
	amountMinor := totalDebit
	if totalCredit > 0 {
		direction = models.LedgerDirectionCredit
		amountMinor = totalCredit
	}
	walletBucket := models.WalletBucketPending
	if hasAvailable {
		walletBucket = models.WalletBucketAvailable
	} else if !hasPending {
		walletBucket = ""
	}

	status := "completed"
	var (
		settledAt               *time.Time
		settlementTransactionID *uuid.UUID
	)
	settlementKey := settlementKeyForTransaction(transaction.IdempotencyKey, metadataMap)
	if settlementKey != "" {
		settlementTx, err := s.ledgerRepo.GetTransactionByIdempotencyKey(ctx, settlementKey)
		if err == nil {
			status = "settled"
			createdAt := settlementTx.CreatedAt
			settledAt = &createdAt
			id := settlementTx.ID
			settlementTransactionID = &id
			walletBucket = models.WalletBucketAvailable
		} else if errors.Is(err, ErrLedgerTransactionNotFound) {
			status = "pending"
		} else {
			return nil, err
		}
	}
	if strings.HasPrefix(transaction.IdempotencyKey, "flutterwave:settle:") {
		status = "settled"
		createdAt := transaction.CreatedAt
		settledAt = &createdAt
	}

	return &models.WalletTransactionDetail{
		TransactionID:           transaction.ID,
		Description:             transaction.Description,
		Currency:                transaction.Currency,
		AmountMinor:             amountMinor,
		Direction:               direction,
		WalletBucket:            walletBucket,
		Status:                  status,
		Type:                    entryType,
		PaymentMethod:           paymentMethod,
		Provider:                provider,
		ProviderTransactionID:   providerTxID,
		ProviderReference:       providerRef,
		TxRef:                   txRef,
		Reference:               reference,
		SettlementTransactionID: settlementTransactionID,
		ReversesTransactionID:   transaction.ReversesTransactionID,
		Entries:                 entries,
		Metadata:                safeWalletMetadata(metadataMap),
		CreatedAt:               transaction.CreatedAt,
		SettledAt:               settledAt,
	}, nil
}

// WalletReceipt builds a user-facing receipt for one owner-visible ledger
// transaction.
func (s *LedgerService) WalletReceipt(
	ctx context.Context,
	userID string,
	transactionID string,
) (*models.WalletReceipt, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	parsedUserID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, ErrLedgerInvalidUserID
	}
	parsedTransactionID, err := uuid.Parse(strings.TrimSpace(transactionID))
	if err != nil {
		return nil, ErrLedgerInvalidTransactionID
	}
	detail, err := s.walletTransactionDetail(ctx, parsedUserID, parsedTransactionID)
	if err != nil {
		return nil, err
	}

	user := models.WalletReceiptUser{ID: parsedUserID}
	if s.authRepo != nil {
		if loaded, err := s.authRepo.GetUserByID(ctx, parsedUserID.String()); err == nil && loaded != nil {
			user.FirstName = loaded.FirstName
			user.LastName = loaded.LastName
			user.Email = loaded.Email
		}
	}

	return &models.WalletReceipt{
		ReceiptNumber:         "RCPT-" + strings.ToUpper(detail.TransactionID.String()),
		IssuedAt:              time.Now().UTC().Truncate(time.Second),
		User:                  user,
		TransactionID:         detail.TransactionID,
		Description:           detail.Description,
		AmountMinor:           detail.AmountMinor,
		AmountDisplay:         formatReceiptAmount(detail.Currency, detail.AmountMinor),
		Currency:              detail.Currency,
		Direction:             detail.Direction,
		Status:                detail.Status,
		Type:                  detail.Type,
		PaymentMethod:         detail.PaymentMethod,
		Provider:              detail.Provider,
		ProviderTransactionID: detail.ProviderTransactionID,
		ProviderReference:     detail.ProviderReference,
		TxRef:                 detail.TxRef,
		Reference:             detail.Reference,
		WalletBucket:          detail.WalletBucket,
		CreatedAt:             detail.CreatedAt,
		SettledAt:             detail.SettledAt,
	}, nil
}

// WalletReceiptPDF renders the receipt as a single-page PDF document.
func (s *LedgerService) WalletReceiptPDF(
	ctx context.Context,
	userID string,
	transactionID string,
) ([]byte, string, error) {
	receipt, err := s.WalletReceipt(ctx, userID, transactionID)
	if err != nil {
		return nil, "", err
	}
	pdf, err := buildWalletReceiptPDF(receipt)
	if err != nil {
		return nil, "", err
	}
	return pdf, fmt.Sprintf("receipt-%s.pdf", receipt.TransactionID.String()), nil
}

func formatReceiptAmount(currency string, amountMinor int64) string {
	sign := ""
	if amountMinor < 0 {
		sign = "-"
		amountMinor = -amountMinor
	}
	return fmt.Sprintf("%s %s%d.%02d", strings.ToUpper(currency), sign, amountMinor/100, amountMinor%100)
}

func decodeWalletMetadata(raw []byte) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var metadata map[string]any
	if err := json.Unmarshal(raw, &metadata); err != nil {
		return nil
	}
	return metadata
}

func metadataStringValue(metadata map[string]any, keys ...string) string {
	for _, key := range keys {
		value, ok := metadata[key]
		if !ok || value == nil {
			continue
		}
		if text, ok := value.(string); ok {
			if trimmed := strings.TrimSpace(text); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

func safeWalletMetadata(metadata map[string]any) map[string]string {
	if len(metadata) == 0 {
		return nil
	}
	result := make(map[string]string)
	for _, key := range walletTransactionSafeMetadataKeys {
		value, ok := metadata[key]
		if !ok || value == nil {
			continue
		}
		switch typed := value.(type) {
		case string:
			if trimmed := strings.TrimSpace(typed); trimmed != "" {
				result[key] = trimmed
			}
		case float64, bool:
			result[key] = fmt.Sprint(typed)
		default:
			if len(result) < maxWalletTransactionMetadataKeys {
				result[key] = strings.TrimSpace(fmt.Sprint(typed))
			}
		}
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

func settlementKeyForTransaction(idempotencyKey string, metadata map[string]any) string {
	switch {
	case strings.HasPrefix(idempotencyKey, "flutterwave:charge:intent:"):
		if intentID := metadataStringValue(metadata, "intent_id"); intentID != "" {
			return "flutterwave:settle:intent:" + intentID
		}
		return "flutterwave:settle:intent:" + strings.TrimPrefix(idempotencyKey, "flutterwave:charge:intent:")
	case strings.HasPrefix(idempotencyKey, "flutterwave:virtual_account_deposit:"):
		if depositID := metadataStringValue(metadata, "deposit_id"); depositID != "" {
			return "flutterwave:settle:deposit:" + depositID
		}
		return "flutterwave:settle:deposit:" + strings.TrimPrefix(idempotencyKey, "flutterwave:virtual_account_deposit:")
	default:
		return ""
	}
}

func walletTypeFromIdempotencyKey(idempotencyKey string) string {
	switch {
	case strings.HasPrefix(idempotencyKey, "flutterwave:charge:intent:"):
		return "wallet_topup"
	case strings.HasPrefix(idempotencyKey, "flutterwave:virtual_account_deposit:"):
		return "virtual_account_deposit"
	case strings.HasPrefix(idempotencyKey, "flutterwave:settle:intent:"):
		return "wallet_topup_settlement"
	case strings.HasPrefix(idempotencyKey, "flutterwave:settle:deposit:"):
		return "virtual_account_deposit_settlement"
	case strings.HasPrefix(idempotencyKey, "campaign:fund:"):
		return "campaign_funding"
	case strings.HasPrefix(idempotencyKey, "campaign:award:"):
		return "campaign_award"
	case strings.HasPrefix(idempotencyKey, "campaign:refund:"):
		return "campaign_refund"
	case strings.HasPrefix(idempotencyKey, "payout:reserve:"):
		return "payout_reserve"
	case strings.HasPrefix(idempotencyKey, "payout:complete:"):
		return "payout_complete"
	case strings.HasPrefix(idempotencyKey, "payout:release:"):
		return "payout_release"
	case strings.HasPrefix(idempotencyKey, "conversion:complete:"):
		return "crypto_deposit_conversion"
	default:
		return "ledger_entry"
	}
}

func firstNonEmptyValue(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
