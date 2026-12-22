package repo

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"uuid"

	"top1/internal/db/sqlc"
	"top1/internal/models"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrPaymentIntentNotFound                = errors.New("payment intent not found")
	ErrPaymentIntentDuplicateTxRef          = errors.New("payment intent tx_ref already exists")
	ErrPaymentIntentDuplicateIdempotencyKey = errors.New("payment intent idempotency key already exists")
	ErrPaymentIntentCheckoutInProgress      = errors.New("payment intent checkout initialization is already in progress")
	ErrPaymentIntentStateConflict           = errors.New("payment intent is not in a payable state")
	ErrFlutterwaveWebhookNotFound           = errors.New("flutterwave webhook event not found")
	ErrFlutterwaveWebhookNotClaimable       = errors.New("flutterwave webhook event is not claimable")
)

type FlutterwaveRepository struct {
	pool    *pgxpool.Pool
	queries *sqlc.Queries
}

func NewFlutterwaveRepository(pool *pgxpool.Pool) *FlutterwaveRepository {
	return &FlutterwaveRepository{
		pool:    pool,
		queries: sqlc.New(pool),
	}
}

func (r *FlutterwaveRepository) CreatePaymentIntent(
	ctx context.Context,
	intent *models.PaymentIntent,
) (*models.PaymentIntent, error) {
	id := intent.ID
	if id == uuid.Nil() {
		id = uuid.New()
	}

	provider := intent.Provider
	if provider == "" {
		provider = models.PaymentProviderFlutterwave
	}

	row, err := r.queries.CreatePaymentIntent(ctx, sqlc.CreatePaymentIntentParams{
		ID:                   toPGUUID(id),
		UserID:               toPGUUID(intent.UserID),
		Provider:             provider,
		TxRef:                intent.TxRef,
		Currency:             intent.Currency,
		AmountMinor:          intent.AmountMinor,
		ClientIdempotencyKey: intent.ClientIdempotencyKey,
	})
	if err != nil {
		if isUniqueViolation(err) {
			if uniqueViolationConstraint(err) == "payment_intents_user_idempotency_key_idx" {
				return nil, ErrPaymentIntentDuplicateIdempotencyKey
			}
			return nil, ErrPaymentIntentDuplicateTxRef
		}
		return nil, err
	}

	mapped := mapPaymentIntent(row)
	return &mapped, nil
}

func (r *FlutterwaveRepository) ListPaymentIntentsByUser(
	ctx context.Context,
	userID uuid.UUID,
	limit int,
	offset int,
) ([]models.PaymentIntent, error) {
	rows, err := r.queries.ListPaymentIntentsByUser(ctx, sqlc.ListPaymentIntentsByUserParams{
		UserID: toPGUUID(userID),
		Limit:  int32(limit),
		Offset: int32(offset),
	})
	if err != nil {
		return nil, err
	}
	intents := make([]models.PaymentIntent, 0, len(rows))
	for _, row := range rows {
		intents = append(intents, mapPaymentIntent(row))
	}
	return intents, nil
}

func (r *FlutterwaveRepository) GetPaymentIntentByID(
	ctx context.Context,
	id uuid.UUID,
) (*models.PaymentIntent, error) {
	row, err := r.queries.GetPaymentIntentByID(ctx, toPGUUID(id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPaymentIntentNotFound
		}
		return nil, err
	}

	mapped := mapPaymentIntent(row)
	return &mapped, nil
}

func (r *FlutterwaveRepository) GetPaymentIntentByTxRef(
	ctx context.Context,
	txRef string,
) (*models.PaymentIntent, error) {
	row, err := r.queries.GetPaymentIntentByTxRef(ctx, txRef)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPaymentIntentNotFound
		}
		return nil, err
	}

	mapped := mapPaymentIntent(row)
	return &mapped, nil
}

func (r *FlutterwaveRepository) GetPaymentIntentByUserAndIdempotencyKey(
	ctx context.Context,
	userID uuid.UUID,
	idempotencyKey string,
) (*models.PaymentIntent, error) {
	row, err := r.queries.GetPaymentIntentByUserAndIdempotencyKey(
		ctx,
		sqlc.GetPaymentIntentByUserAndIdempotencyKeyParams{
			UserID:               toPGUUID(userID),
			ClientIdempotencyKey: &idempotencyKey,
		},
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPaymentIntentNotFound
		}
		return nil, err
	}

	mapped := mapPaymentIntent(row)
	return &mapped, nil
}

func (r *FlutterwaveRepository) MarkPaymentIntentSucceeded(
	ctx context.Context,
	id uuid.UUID,
	providerTransactionID string,
	providerStatus string,
) (*models.PaymentIntent, error) {
	row, err := r.queries.MarkPaymentIntentSucceeded(
		ctx,
		sqlc.MarkPaymentIntentSucceededParams{
			ID:                    toPGUUID(id),
			ProviderTransactionID: &providerTransactionID,
			ProviderStatus:        &providerStatus,
		},
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPaymentIntentStateConflict
		}
		if isUniqueViolation(err) {
			return nil, ErrPaymentIntentStateConflict
		}
		return nil, err
	}

	mapped := mapPaymentIntent(row)
	return &mapped, nil
}

func (r *FlutterwaveRepository) MarkPaymentIntentFailed(
	ctx context.Context,
	id uuid.UUID,
	providerTransactionID string,
	providerStatus string,
	reason string,
) (bool, error) {
	rows, err := r.queries.MarkPaymentIntentFailed(ctx, sqlc.MarkPaymentIntentFailedParams{
		ID:                    toPGUUID(id),
		ProviderTransactionID: &providerTransactionID,
		ProviderStatus:        &providerStatus,
		FailureReason:         &reason,
	})
	if err != nil {
		return false, err
	}
	return rows > 0, nil
}

// ClaimPaymentIntentCheckoutInitialization atomically claims the right to
// initialize a Flutterwave checkout link for one payable intent. If no claim is
// possible because the link already exists or another initialization is in
// progress, claimed=false and the current intent/state is returned.
func (r *FlutterwaveRepository) ClaimPaymentIntentCheckoutInitialization(
	ctx context.Context,
	id uuid.UUID,
) (*models.PaymentIntent, bool, error) {
	row, err := r.queries.ClaimPaymentIntentCheckoutInitialization(
		ctx,
		toPGUUID(id),
	)
	if err == nil {
		mapped := mapPaymentIntent(row)
		return &mapped, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, false, err
	}

	existing, getErr := r.queries.GetPaymentIntentByID(ctx, toPGUUID(id))
	if getErr != nil {
		if errors.Is(getErr, pgx.ErrNoRows) {
			return nil, false, ErrPaymentIntentNotFound
		}
		return nil, false, getErr
	}
	mapped := mapPaymentIntent(existing)
	if mapped.CheckoutURL != nil && strings.TrimSpace(*mapped.CheckoutURL) != "" {
		return &mapped, false, nil
	}
	if mapped.Status != models.PaymentIntentStatusPending &&
		mapped.Status != models.PaymentIntentStatusProcessing {
		return &mapped, false, ErrPaymentIntentStateConflict
	}
	return &mapped, false, ErrPaymentIntentCheckoutInProgress
}

func (r *FlutterwaveRepository) MarkPaymentIntentCheckoutInitialized(
	ctx context.Context,
	id uuid.UUID,
	checkoutURL string,
) (*models.PaymentIntent, error) {
	row, err := r.queries.MarkPaymentIntentCheckoutInitialized(
		ctx,
		sqlc.MarkPaymentIntentCheckoutInitializedParams{
			ID:          toPGUUID(id),
			CheckoutUrl: &checkoutURL,
		},
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPaymentIntentStateConflict
		}
		return nil, err
	}
	mapped := mapPaymentIntent(row)
	return &mapped, nil
}

func (r *FlutterwaveRepository) MarkPaymentIntentCheckoutInitializationFailed(
	ctx context.Context,
	id uuid.UUID,
	lastError string,
) (bool, error) {
	rows, err := r.queries.MarkPaymentIntentCheckoutInitializationFailed(
		ctx,
		sqlc.MarkPaymentIntentCheckoutInitializationFailedParams{
			ID:                toPGUUID(id),
			CheckoutLastError: &lastError,
		},
	)
	if err != nil {
		return false, err
	}
	return rows > 0, nil
}

type CreateWebhookEventParams struct {
	PayloadHash           string
	EventType             string
	ProviderTxRef         *string
	ProviderTransactionID *string
	Payload               []byte
	Status                string
	Outcome               *string
	ProcessedAt           *time.Time
}

// RecordWebhookEvent archives one delivery. If the exact payload was already
// archived it returns the existing event and created=false.
func (r *FlutterwaveRepository) RecordWebhookEvent(
	ctx context.Context,
	params CreateWebhookEventParams,
) (*models.FlutterwaveWebhookEvent, bool, error) {
	var processedAt pgtype.Timestamptz
	if params.ProcessedAt != nil {
		processedAt = pgtype.Timestamptz{Time: *params.ProcessedAt, Valid: true}
	}

	row, err := r.queries.CreateFlutterwaveWebhookEvent(
		ctx,
		sqlc.CreateFlutterwaveWebhookEventParams{
			ID:                    toPGUUID(uuid.New()),
			PayloadHash:           params.PayloadHash,
			EventType:             params.EventType,
			ProviderTxRef:         params.ProviderTxRef,
			ProviderTransactionID: params.ProviderTransactionID,
			Payload:               params.Payload,
			Status:                params.Status,
			Outcome:               params.Outcome,
			ProcessedAt:           processedAt,
		},
	)
	if err == nil {
		mapped := mapFlutterwaveWebhookEvent(row)
		return &mapped, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, false, err
	}

	existing, err := r.queries.GetFlutterwaveWebhookEventByPayloadHash(
		ctx,
		params.PayloadHash,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, false, ErrFlutterwaveWebhookNotFound
		}
		return nil, false, err
	}

	mapped := mapFlutterwaveWebhookEvent(existing)
	return &mapped, false, nil
}

func (r *FlutterwaveRepository) GetWebhookEventByID(
	ctx context.Context,
	id uuid.UUID,
) (*models.FlutterwaveWebhookEvent, error) {
	row, err := r.queries.GetFlutterwaveWebhookEventByID(ctx, toPGUUID(id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrFlutterwaveWebhookNotFound
		}
		return nil, err
	}

	mapped := mapFlutterwaveWebhookEvent(row)
	return &mapped, nil
}

// ClaimWebhookEvent atomically moves a received, failed or stale-processing
// event into processing and increments its attempt counter.
func (r *FlutterwaveRepository) ClaimWebhookEvent(
	ctx context.Context,
	id uuid.UUID,
) (*models.FlutterwaveWebhookEvent, error) {
	row, err := r.queries.ClaimFlutterwaveWebhookEvent(ctx, toPGUUID(id))
	if err == nil {
		mapped := mapFlutterwaveWebhookEvent(row)
		return &mapped, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	existing, getErr := r.queries.GetFlutterwaveWebhookEventByID(ctx, toPGUUID(id))
	if getErr != nil {
		if errors.Is(getErr, pgx.ErrNoRows) {
			return nil, ErrFlutterwaveWebhookNotFound
		}
		return nil, getErr
	}

	// A processed, ignored, or actively processing event does not need another
	// worker. Concurrent duplicate tasks treat that as a successful no-op.
	_ = existing
	return nil, ErrFlutterwaveWebhookNotClaimable
}

func (r *FlutterwaveRepository) CompleteWebhookEvent(
	ctx context.Context,
	id uuid.UUID,
	status string,
	outcome string,
) error {
	rows, err := r.queries.CompleteFlutterwaveWebhookEvent(
		ctx,
		sqlc.CompleteFlutterwaveWebhookEventParams{
			ID:      toPGUUID(id),
			Status:  status,
			Outcome: &outcome,
		},
	)
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrFlutterwaveWebhookNotClaimable
	}
	return nil
}

func (r *FlutterwaveRepository) FailWebhookEvent(
	ctx context.Context,
	id uuid.UUID,
	outcome *string,
	lastError string,
) error {
	_, err := r.queries.FailFlutterwaveWebhookEvent(
		ctx,
		sqlc.FailFlutterwaveWebhookEventParams{
			ID:        toPGUUID(id),
			Outcome:   outcome,
			LastError: &lastError,
		},
	)
	return err
}

func mapPaymentIntent(row sqlc.PaymentIntent) models.PaymentIntent {
	return models.PaymentIntent{
		ID:                    uuid.UUID(row.ID.Bytes),
		UserID:                uuid.UUID(row.UserID.Bytes),
		Provider:              row.Provider,
		TxRef:                 row.TxRef,
		Currency:              row.Currency,
		AmountMinor:           row.AmountMinor,
		Status:                row.Status,
		ProviderTransactionID: row.ProviderTransactionID,
		ProviderStatus:        row.ProviderStatus,
		FailureReason:         row.FailureReason,
		SucceededAt:           nullableTime(row.SucceededAt),
		CreatedAt:             row.CreatedAt.Time,
		UpdatedAt:             row.UpdatedAt.Time,

		ClientIdempotencyKey:   row.ClientIdempotencyKey,
		CheckoutURL:            row.CheckoutUrl,
		CheckoutInitializingAt: nullableTime(row.CheckoutInitializingAt),
		CheckoutInitializedAt:  nullableTime(row.CheckoutInitializedAt),
		CheckoutLastError:      row.CheckoutLastError,
	}
}

func mapFlutterwaveWebhookEvent(
	row sqlc.FlutterwaveWebhookEvent,
) models.FlutterwaveWebhookEvent {
	payload := append(json.RawMessage(nil), row.Payload...)
	if len(payload) == 0 {
		payload = json.RawMessage("{}")
	}

	return models.FlutterwaveWebhookEvent{
		ID:                    uuid.UUID(row.ID.Bytes),
		PayloadHash:           row.PayloadHash,
		EventType:             row.EventType,
		ProviderTxRef:         row.ProviderTxRef,
		ProviderTransactionID: row.ProviderTransactionID,
		Payload:               payload,
		Status:                row.Status,
		Outcome:               row.Outcome,
		Attempts:              row.Attempts,
		LastError:             row.LastError,
		ReceivedAt:            row.ReceivedAt.Time,
		ProcessedAt:           nullableTime(row.ProcessedAt),
		UpdatedAt:             row.UpdatedAt.Time,
	}
}

func isUniqueViolation(err error) bool {
	return uniqueViolationConstraint(err) != ""
}

func uniqueViolationConstraint(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return pgErr.ConstraintName
	}
	return ""
}
