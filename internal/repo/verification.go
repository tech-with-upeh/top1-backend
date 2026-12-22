package repo

import (
	"context"
	"encoding/json"
	"errors"
	"time"
	"uuid"

	"top1/internal/db/sqlc"
	"top1/internal/models"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrRepresentativeVerificationNotFound = errors.New("representative verification not found")

type VerificationRepository struct {
	pool    *pgxpool.Pool
	queries *sqlc.Queries
}

func NewVerificationRepository(pool *pgxpool.Pool) *VerificationRepository {
	return &VerificationRepository{
		pool:    pool,
		queries: sqlc.New(pool),
	}
}

func (r *VerificationRepository) CreateSession(
	ctx context.Context,
	profileID uuid.UUID,
	userID uuid.UUID,
	providerSessionID string,
	sessionURL string,
) (*models.RepresentativeVerificationSession, error) {
	row, err := r.queries.CreateRepresentativeVerification(
		ctx,
		sqlc.CreateRepresentativeVerificationParams{
			ProfileID:         toPGUUID(profileID),
			UserID:            toPGUUID(userID),
			ProviderSessionID: &providerSessionID,
			SessionUrl:        &sessionURL,
		},
	)
	if err != nil {
		return nil, err
	}

	return mapRepresentativeVerificationSession(row), nil
}

func (r *VerificationRepository) GetByProviderID(
	ctx context.Context,
	providerSessionID string,
) (*models.RepresentativeVerificationSession, error) {
	row, err := r.queries.GetRepresentativeVerificationByProviderID(ctx, &providerSessionID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrRepresentativeVerificationNotFound
		}
		return nil, err
	}

	return mapRepresentativeVerificationSession(row), nil
}

func (r *VerificationRepository) GetLatestByProfileID(
	ctx context.Context,
	profileID uuid.UUID,
) (*models.RepresentativeVerificationSession, error) {
	row, err := r.queries.GetLatestRepresentativeVerificationByProfileID(ctx, toPGUUID(profileID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrRepresentativeVerificationNotFound
		}
		return nil, err
	}

	return mapRepresentativeVerificationSession(row), nil
}

func (r *VerificationRepository) GetLiveByProfileID(
	ctx context.Context,
	profileID uuid.UUID,
) (*models.RepresentativeVerificationSession, error) {
	row, err := r.queries.GetLiveRepresentativeVerificationByProfileID(ctx, toPGUUID(profileID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrRepresentativeVerificationNotFound
		}
		return nil, err
	}

	return mapRepresentativeVerificationSession(row), nil
}

func (r *VerificationRepository) GetApprovedByUserID(
	ctx context.Context,
	userID uuid.UUID,
) (*models.RepresentativeVerificationSession, error) {
	row, err := r.queries.GetApprovedRepresentativeVerificationByUserID(ctx, toPGUUID(userID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrRepresentativeVerificationNotFound
		}
		return nil, err
	}

	return mapRepresentativeVerificationSession(row), nil
}

func (r *VerificationRepository) Update(
	ctx context.Context,
	session *models.RepresentativeVerificationSession,
) error {
	summary, err := marshalSummary(session.Summary)
	if err != nil {
		return err
	}

	var decidedAt pgtype.Timestamptz
	if session.DecidedAt != nil {
		decidedAt = pgtype.Timestamptz{Time: *session.DecidedAt, Valid: true}
	}

	return r.queries.UpdateRepresentativeVerification(
		ctx,
		sqlc.UpdateRepresentativeVerificationParams{
			ID:            toPGUUID(session.ID),
			Status:        session.Status,
			Summary:       summary,
			Decision:      session.Decision,
			FailureReason: session.FailureReason,
			DecidedAt:     decidedAt,
		},
	)
}

// CreateReusedApproval records the tier-2 approval for another business the
// same user is authorized to represent. No new Didit session is created.
func (r *VerificationRepository) CreateReusedApproval(
	ctx context.Context,
	profileID uuid.UUID,
	userID uuid.UUID,
	summary *models.RepresentativeVerificationSummary,
) (*models.RepresentativeVerificationSession, error) {
	encoded, err := marshalSummary(summary)
	if err != nil {
		return nil, err
	}

	row, err := r.queries.CreateReusedRepresentativeVerification(
		ctx,
		sqlc.CreateReusedRepresentativeVerificationParams{
			ProfileID: toPGUUID(profileID),
			UserID:    toPGUUID(userID),
			Summary:   encoded,
		},
	)
	if err != nil {
		return nil, err
	}

	return mapRepresentativeVerificationSession(row), nil
}

// SetBusinessRepresentativeVerified advances the business to tier 2 (never
// back) and records who verified it and in what role.
func (r *VerificationRepository) SetBusinessRepresentativeVerified(
	ctx context.Context,
	profileID uuid.UUID,
	verifiedBy uuid.UUID,
	role *string,
	kycExpiresAt *time.Time,
) error {
	var expires pgtype.Timestamptz
	if kycExpiresAt != nil {
		expires = pgtype.Timestamptz{Time: *kycExpiresAt, Valid: true}
	}

	return r.queries.SetBusinessRepresentativeVerified(
		ctx,
		sqlc.SetBusinessRepresentativeVerifiedParams{
			ProfileID:                  toPGUUID(profileID),
			RepresentativeVerifiedBy:   toPGUUID(verifiedBy),
			RepresentativeRole:         role,
			RepresentativeKycExpiresAt: expires,
		},
	)
}

// RecordWebhookEvent inserts the event id. It returns false when the event was
// already processed, which makes deliveries idempotent across retries.
func (r *VerificationRepository) RecordWebhookEvent(
	ctx context.Context,
	eventID string,
	webhookType string,
	sessionID *string,
	status *string,
	payload []byte,
) (bool, error) {
	rows, err := r.queries.CreateDiditWebhookEvent(
		ctx,
		sqlc.CreateDiditWebhookEventParams{
			EventID:     eventID,
			WebhookType: webhookType,
			SessionID:   sessionID,
			Status:      status,
			Payload:     payload,
		},
	)
	if err != nil {
		return false, err
	}

	return rows > 0, nil
}

func (r *VerificationRepository) FinishWebhookEvent(
	ctx context.Context,
	eventID string,
	outcome string,
) error {
	return r.queries.FinishDiditWebhookEvent(ctx, sqlc.FinishDiditWebhookEventParams{
		EventID: eventID,
		Outcome: outcome,
	})
}

func mapRepresentativeVerificationSession(
	row sqlc.RepresentativeVerification,
) *models.RepresentativeVerificationSession {
	session := &models.RepresentativeVerificationSession{
		ID:                uuid.UUID(row.ID.Bytes),
		ProfileID:         uuid.UUID(row.ProfileID.Bytes),
		UserID:            uuid.UUID(row.UserID.Bytes),
		Provider:          row.Provider,
		ProviderSessionID: row.ProviderSessionID,
		SessionURL:        row.SessionUrl,
		Status:            row.Status,
		ConsentGivenAt:    nullableTime(row.ConsentGivenAt),
		SubmittedAt:       nullableTime(row.SubmittedAt),
		DecidedAt:         nullableTime(row.DecidedAt),
		LastEventAt:       nullableTime(row.LastEventAt),
		FailureReason:     row.FailureReason,
		CreatedAt:         row.CreatedAt.Time,
		UpdatedAt:         row.UpdatedAt.Time,
	}

	if len(row.Decision) > 0 && string(row.Decision) != "null" {
		session.Decision = json.RawMessage(row.Decision)
	}

	if len(row.Summary) > 0 && string(row.Summary) != "null" {
		var summary models.RepresentativeVerificationSummary
		if err := json.Unmarshal(row.Summary, &summary); err == nil {
			session.Summary = &summary
		}
	}

	return session
}

func marshalSummary(summary *models.RepresentativeVerificationSummary) ([]byte, error) {
	if summary == nil {
		return nil, nil
	}

	return json.Marshal(summary)
}

func toPGUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}
