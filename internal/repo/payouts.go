package repo

import (
	"context"
	"errors"
	"strings"
	"uuid"

	"top1/internal/db/sqlc"
	"top1/internal/models"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrPayoutNotFound             = errors.New("payout not found")
	ErrPayoutStateConflict        = errors.New("payout state does not allow this operation")
	ErrPayoutDuplicateIdempotency = errors.New("payout idempotency key already exists")
)

type PayoutRepository struct {
	pool    *pgxpool.Pool
	queries *sqlc.Queries
}

func NewPayoutRepository(pool *pgxpool.Pool) *PayoutRepository {
	return &PayoutRepository{
		pool:    pool,
		queries: sqlc.New(pool),
	}
}

func (r *PayoutRepository) CreatePayout(
	ctx context.Context,
	payout *models.Payout,
) (*models.Payout, error) {
	id := payout.ID
	if id == uuid.Nil() {
		id = uuid.New()
	}
	provider := strings.TrimSpace(payout.Provider)
	if provider == "" {
		provider = models.PaymentProviderFlutterwave
	}
	var accountName *string
	if payout.AccountName != nil && strings.TrimSpace(*payout.AccountName) != "" {
		trimmed := strings.TrimSpace(*payout.AccountName)
		accountName = &trimmed
	}
	destinationCurrency := strings.ToUpper(strings.TrimSpace(payout.DestinationCurrency))
	if destinationCurrency == "" {
		destinationCurrency = payout.Currency
	}
	destinationType := strings.ToLower(strings.TrimSpace(payout.DestinationType))
	if destinationType == "" {
		destinationType = models.PayoutDestinationTypeBank
	}
	destinationAmountMinor := payout.DestinationAmountMinor
	if destinationAmountMinor <= 0 {
		destinationAmountMinor = payout.AmountMinor
	}
	conversionAmountMinor := payout.ConversionAmountMinor
	row, err := r.queries.CreatePayout(ctx, sqlc.CreatePayoutParams{
		ID:                     toPGUUID(id),
		UserID:                 toPGUUID(payout.UserID),
		Provider:               provider,
		ProviderReference:      payout.ProviderReference,
		ClientIdempotencyKey:   payout.ClientIdempotencyKey,
		Currency:               payout.Currency,
		AmountMinor:            payout.AmountMinor,
		Corridor:               payout.Corridor,
		AccountBank:            payout.AccountBank,
		AccountNumberEncrypted: append([]byte(nil), payout.AccountNumberEncrypted...),
		AccountNumberLast4:     payout.AccountNumberLast4,
		AccountName:            accountName,
		PayoutDetailsEncrypted: append([]byte(nil), payout.PayoutDetailsEncrypted...),
		DestinationCurrency:    destinationCurrency,
		DestinationType:        destinationType,
		DestinationAmountMinor: &destinationAmountMinor,
		ConversionAmountMinor:  conversionAmountMinor,
	})
	if err != nil {
		if isUniqueViolation(err) &&
			uniqueViolationConstraint(err) == "payouts_user_idempotency_key_idx" {
			return nil, ErrPayoutDuplicateIdempotency
		}
		return nil, err
	}
	mapped := mapPayout(row)
	return &mapped, nil
}

func (r *PayoutRepository) GetPayoutByID(
	ctx context.Context,
	id uuid.UUID,
) (*models.Payout, error) {
	row, err := r.queries.GetPayoutByID(ctx, toPGUUID(id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPayoutNotFound
		}
		return nil, err
	}
	mapped := mapPayout(row)
	return &mapped, nil
}

func (r *PayoutRepository) GetPayoutByProviderTransferID(
	ctx context.Context,
	provider string,
	transferID string,
) (*models.Payout, error) {
	if strings.TrimSpace(provider) == "" {
		provider = models.PaymentProviderFlutterwave
	}
	row, err := r.queries.GetPayoutByProviderTransferID(
		ctx,
		sqlc.GetPayoutByProviderTransferIDParams{
			Provider:           provider,
			ProviderTransferID: &transferID,
		},
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPayoutNotFound
		}
		return nil, err
	}
	mapped := mapPayout(row)
	return &mapped, nil
}

func (r *PayoutRepository) GetPayoutByUserAndIdempotencyKey(
	ctx context.Context,
	userID uuid.UUID,
	idempotencyKey string,
) (*models.Payout, error) {
	row, err := r.queries.GetPayoutByUserAndIdempotencyKey(
		ctx,
		sqlc.GetPayoutByUserAndIdempotencyKeyParams{
			UserID:               toPGUUID(userID),
			ClientIdempotencyKey: &idempotencyKey,
		},
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPayoutNotFound
		}
		return nil, err
	}
	mapped := mapPayout(row)
	return &mapped, nil
}

func (r *PayoutRepository) ListPayoutsByUser(
	ctx context.Context,
	userID uuid.UUID,
	limit int,
	offset int,
) ([]models.Payout, error) {
	rows, err := r.queries.ListPayoutsByUser(ctx, sqlc.ListPayoutsByUserParams{
		UserID: toPGUUID(userID),
		Limit:  int32(limit),
		Offset: int32(offset),
	})
	if err != nil {
		return nil, err
	}
	return mapPayouts(rows), nil
}

func (r *PayoutRepository) ListPayoutsAdmin(
	ctx context.Context,
	status string,
	limit int,
	offset int,
) ([]models.Payout, error) {
	rows, err := r.queries.ListPayoutsAdmin(ctx, sqlc.ListPayoutsAdminParams{
		Column1: status,
		Limit:   int32(limit),
		Offset:  int32(offset),
	})
	if err != nil {
		return nil, err
	}
	return mapPayouts(rows), nil
}

func (r *PayoutRepository) ClaimPayoutProcessing(
	ctx context.Context,
	id uuid.UUID,
	reserveLedgerTransactionID uuid.UUID,
) (*models.Payout, error) {
	row, err := r.queries.ClaimPayoutProcessing(ctx, sqlc.ClaimPayoutProcessingParams{
		ID:                         toPGUUID(id),
		ReserveLedgerTransactionID: toPGUUID(reserveLedgerTransactionID),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPayoutStateConflict
		}
		return nil, err
	}
	mapped := mapPayout(row)
	return &mapped, nil
}

func (r *PayoutRepository) MarkPayoutProviderProcessing(
	ctx context.Context,
	id uuid.UUID,
	providerTransferID string,
	providerStatus string,
) (*models.Payout, error) {
	row, err := r.queries.MarkPayoutProviderProcessing(
		ctx,
		sqlc.MarkPayoutProviderProcessingParams{
			ID:                 toPGUUID(id),
			ProviderTransferID: &providerTransferID,
			ProviderStatus:     &providerStatus,
		},
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPayoutStateConflict
		}
		return nil, err
	}
	mapped := mapPayout(row)
	return &mapped, nil
}

func (r *PayoutRepository) MarkPayoutPaid(
	ctx context.Context,
	id uuid.UUID,
	providerStatus string,
	feeMinor int64,
	feeCurrency string,
	completionLedgerTransactionID uuid.UUID,
) (*models.Payout, error) {
	var feeCurrencyPtr *string
	if trimmed := strings.ToUpper(strings.TrimSpace(feeCurrency)); trimmed != "" {
		feeCurrencyPtr = &trimmed
	}
	row, err := r.queries.MarkPayoutPaid(ctx, sqlc.MarkPayoutPaidParams{
		ID:                            toPGUUID(id),
		ProviderStatus:                &providerStatus,
		FeeMinor:                      feeMinor,
		FeeCurrency:                   feeCurrencyPtr,
		CompletionLedgerTransactionID: toPGUUID(completionLedgerTransactionID),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPayoutStateConflict
		}
		return nil, err
	}
	mapped := mapPayout(row)
	return &mapped, nil
}

func (r *PayoutRepository) MarkPayoutFailed(
	ctx context.Context,
	id uuid.UUID,
	providerStatus string,
	reason string,
) (*models.Payout, error) {
	var statusPtr *string
	if strings.TrimSpace(providerStatus) != "" {
		trimmed := strings.TrimSpace(providerStatus)
		statusPtr = &trimmed
	}
	trimmedReason := strings.TrimSpace(reason)
	row, err := r.queries.MarkPayoutFailed(ctx, sqlc.MarkPayoutFailedParams{
		ID:             toPGUUID(id),
		ProviderStatus: statusPtr,
		FailureReason:  &trimmedReason,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPayoutStateConflict
		}
		return nil, err
	}
	mapped := mapPayout(row)
	return &mapped, nil
}

// RecordPayoutProviderError records an ambiguous provider outcome while
// keeping the payout in processing (reserved funds remain held for review).
func (r *PayoutRepository) RecordPayoutProviderError(
	ctx context.Context,
	id uuid.UUID,
	providerStatus string,
	reason string,
) (*models.Payout, error) {
	var statusPtr *string
	if strings.TrimSpace(providerStatus) != "" {
		trimmed := strings.TrimSpace(providerStatus)
		statusPtr = &trimmed
	}
	trimmedReason := strings.TrimSpace(reason)
	row, err := r.queries.RecordPayoutProviderError(ctx, sqlc.RecordPayoutProviderErrorParams{
		ID:             toPGUUID(id),
		ProviderStatus: statusPtr,
		FailureReason:  &trimmedReason,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPayoutStateConflict
		}
		return nil, err
	}
	mapped := mapPayout(row)
	return &mapped, nil
}

func (r *PayoutRepository) ListPayoutsForReconciliation(
	ctx context.Context,
	limit int,
) ([]models.Payout, error) {
	rows, err := r.queries.ListPayoutsForReconciliation(ctx, int32(limit))
	if err != nil {
		return nil, err
	}
	return mapPayouts(rows), nil
}

func (r *PayoutRepository) MarkPayoutReleased(
	ctx context.Context,
	id uuid.UUID,
	releaseLedgerTransactionID uuid.UUID,
) (*models.Payout, error) {
	row, err := r.queries.MarkPayoutReleased(ctx, sqlc.MarkPayoutReleasedParams{
		ID:                         toPGUUID(id),
		ReleaseLedgerTransactionID: toPGUUID(releaseLedgerTransactionID),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPayoutStateConflict
		}
		return nil, err
	}
	mapped := mapPayout(row)
	return &mapped, nil
}

func (r *PayoutRepository) GetPayoutByConversionTransferID(
	ctx context.Context,
	conversionTransferID string,
) (*models.Payout, error) {
	row, err := r.queries.GetPayoutByConversionTransferID(ctx, &conversionTransferID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPayoutNotFound
		}
		return nil, err
	}
	mapped := mapPayout(row)
	return &mapped, nil
}

func (r *PayoutRepository) MarkPayoutConversionProcessing(
	ctx context.Context,
	id uuid.UUID,
	conversionTransferID string,
	providerStatus string,
) (*models.Payout, error) {
	row, err := r.queries.MarkPayoutConversionProcessing(
		ctx,
		sqlc.MarkPayoutConversionProcessingParams{
			ID:                   toPGUUID(id),
			ConversionTransferID: &conversionTransferID,
			ProviderStatus:       &providerStatus,
		},
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPayoutStateConflict
		}
		return nil, err
	}
	mapped := mapPayout(row)
	return &mapped, nil
}

func (r *PayoutRepository) RecordPayoutConversionFee(
	ctx context.Context,
	id uuid.UUID,
	conversionAmountMinor int64,
	conversionFeeMinor int64,
	conversionFeeCurrency string,
) (*models.Payout, error) {
	var currencyPtr *string
	if trimmed := strings.ToUpper(strings.TrimSpace(conversionFeeCurrency)); trimmed != "" {
		currencyPtr = &trimmed
	}
	row, err := r.queries.RecordPayoutConversionFee(ctx, sqlc.RecordPayoutConversionFeeParams{
		ID:                    toPGUUID(id),
		ConversionAmountMinor: conversionAmountMinor,
		ConversionFeeMinor:    conversionFeeMinor,
		ConversionFeeCurrency: currencyPtr,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPayoutStateConflict
		}
		return nil, err
	}
	mapped := mapPayout(row)
	return &mapped, nil
}

func mapPayouts(rows []sqlc.Payout) []models.Payout {
	payouts := make([]models.Payout, 0, len(rows))
	for _, row := range rows {
		payouts = append(payouts, mapPayout(row))
	}
	return payouts
}

func mapPayout(row sqlc.Payout) models.Payout {
	return models.Payout{
		ID:                     uuid.UUID(row.ID.Bytes),
		UserID:                 uuid.UUID(row.UserID.Bytes),
		Provider:               row.Provider,
		ProviderReference:      row.ProviderReference,
		ProviderTransferID:     row.ProviderTransferID,
		Currency:               row.Currency,
		AmountMinor:            row.AmountMinor,
		DestinationCurrency:    row.DestinationCurrency,
		DestinationType:        row.DestinationType,
		DestinationAmountMinor: derefInt64(row.DestinationAmountMinor),
		Corridor:               row.Corridor,
		AccountBank:            row.AccountBank,
		AccountNumberMasked:    "****" + row.AccountNumberLast4,
		AccountName:            row.AccountName,
		Status:                 row.Status,
		ProviderStatus:         row.ProviderStatus,
		FeeMinor:               row.FeeMinor,
		FeeCurrency:            row.FeeCurrency,
		ConversionAmountMinor:  row.ConversionAmountMinor,
		ConversionFeeMinor:     row.ConversionFeeMinor,
		ConversionFeeCurrency:  row.ConversionFeeCurrency,
		ConversionTransferID:   row.ConversionTransferID,
		FailureReason:          row.FailureReason,
		ReserveLedgerTxID:      nullableUUID(row.ReserveLedgerTransactionID),
		CompletionLedgerTxID:   nullableUUID(row.CompletionLedgerTransactionID),
		ReleaseLedgerTxID:      nullableUUID(row.ReleaseLedgerTransactionID),
		CompletedAt:            nullableTime(row.CompletedAt),
		CreatedAt:              row.CreatedAt.Time,
		UpdatedAt:              row.UpdatedAt.Time,
		ClientIdempotencyKey:   row.ClientIdempotencyKey,
		AccountNumberEncrypted: append([]byte(nil), row.AccountNumberEncrypted...),
		AccountNumberLast4:     row.AccountNumberLast4,
		PayoutDetailsEncrypted: append([]byte(nil), row.PayoutDetailsEncrypted...),
	}
}

func derefInt64(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}
