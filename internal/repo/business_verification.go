package repo

import (
	"context"
	"encoding/json"
	"errors"
	"uuid"

	"top1/internal/db/sqlc"
	"top1/internal/models"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

var ErrBusinessVerificationNotFound = errors.New("business verification not found")

func (r *VerificationRepository) CreateBusinessSession(
	ctx context.Context,
	profileID uuid.UUID,
	userID uuid.UUID,
	providerSessionID string,
	sessionURL string,
) (*models.BusinessVerificationSession, error) {
	row, err := r.queries.CreateBusinessVerification(
		ctx,
		sqlc.CreateBusinessVerificationParams{
			ProfileID:         toPGUUID(profileID),
			UserID:            toPGUUID(userID),
			ProviderSessionID: &providerSessionID,
			SessionUrl:        &sessionURL,
		},
	)
	if err != nil {
		return nil, err
	}

	return mapBusinessVerificationSession(row), nil
}

func (r *VerificationRepository) GetBusinessByProviderID(
	ctx context.Context,
	providerSessionID string,
) (*models.BusinessVerificationSession, error) {
	row, err := r.queries.GetBusinessVerificationByProviderID(ctx, &providerSessionID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrBusinessVerificationNotFound
		}
		return nil, err
	}

	return mapBusinessVerificationSession(row), nil
}

func (r *VerificationRepository) GetLatestBusinessByProfileID(
	ctx context.Context,
	profileID uuid.UUID,
) (*models.BusinessVerificationSession, error) {
	row, err := r.queries.GetLatestBusinessVerificationByProfileID(ctx, toPGUUID(profileID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrBusinessVerificationNotFound
		}
		return nil, err
	}

	return mapBusinessVerificationSession(row), nil
}

func (r *VerificationRepository) GetLiveBusinessByProfileID(
	ctx context.Context,
	profileID uuid.UUID,
) (*models.BusinessVerificationSession, error) {
	row, err := r.queries.GetLiveBusinessVerificationByProfileID(ctx, toPGUUID(profileID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrBusinessVerificationNotFound
		}
		return nil, err
	}

	return mapBusinessVerificationSession(row), nil
}

func (r *VerificationRepository) UpdateBusiness(
	ctx context.Context,
	session *models.BusinessVerificationSession,
) error {
	summary, err := marshalBusinessSummary(session.Summary)
	if err != nil {
		return err
	}

	var decidedAt pgtype.Timestamptz
	if session.DecidedAt != nil {
		decidedAt = pgtype.Timestamptz{Time: *session.DecidedAt, Valid: true}
	}

	return r.queries.UpdateBusinessVerification(
		ctx,
		sqlc.UpdateBusinessVerificationParams{
			ID:            toPGUUID(session.ID),
			Status:        session.Status,
			Summary:       summary,
			Decision:      session.Decision,
			FailureReason: session.FailureReason,
			DecidedAt:     decidedAt,
		},
	)
}

// SetBusinessVerified advances the business to tier 3 (never back) and records
// the verifying member plus the registry company facts.
func (r *VerificationRepository) SetBusinessVerified(
	ctx context.Context,
	profileID uuid.UUID,
	verifiedBy uuid.UUID,
	role *string,
	summary *models.BusinessVerificationSummary,
) error {
	var legalName, regNumber, country, status *string
	if summary != nil {
		legalName = optionalString(summary.LegalName)
		regNumber = optionalString(summary.RegistrationNumber)
		country = optionalString(summary.CountryCode)
		status = optionalString(summary.RegistryStatus)
	}

	return r.queries.SetBusinessVerified(
		ctx,
		sqlc.SetBusinessVerifiedParams{
			ProfileID:                  toPGUUID(profileID),
			BusinessVerifiedBy:         toPGUUID(verifiedBy),
			BusinessVerifiedRole:       role,
			BusinessLegalName:          legalName,
			BusinessRegistrationNumber: regNumber,
			BusinessRegistryCountry:    country,
			BusinessRegistryStatus:     status,
		},
	)
}

func mapBusinessVerificationSession(
	row sqlc.BusinessVerification,
) *models.BusinessVerificationSession {
	session := &models.BusinessVerificationSession{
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
		var summary models.BusinessVerificationSummary
		if err := json.Unmarshal(row.Summary, &summary); err == nil {
			session.Summary = &summary
		}
	}

	return session
}

func marshalBusinessSummary(summary *models.BusinessVerificationSummary) ([]byte, error) {
	if summary == nil {
		return nil, nil
	}

	return json.Marshal(summary)
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}
