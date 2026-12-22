package repo

import (
	"context"
	"errors"
	"uuid"

	"top1/internal/db/sqlc"
	"top1/internal/models"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type BusinessRepository struct {
	pool    *pgxpool.Pool
	queries *sqlc.Queries
}

func NewBusinessRepository(pool *pgxpool.Pool) *BusinessRepository {
	return &BusinessRepository{
		pool:    pool,
		queries: sqlc.New(pool),
	}
}

func (r *BusinessRepository) CreateOnboarding(
	ctx context.Context,
	userID string,
	input models.BusinessOnboarding,
) (*models.BusinessProfile, error) {
	parsedUserID, err := parseUUID(userID)
	if err != nil {
		return nil, err
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	q := r.queries.WithTx(tx)

	profile, err := q.CreateBusinessProfile(ctx, sqlc.CreateBusinessProfileParams{
		UserID:      parsedUserID,
		DisplayName: input.DisplayName,
		Bio:         input.Description,
		Country:     input.Country,
		City:        input.City,
		Timezone:    input.Timezone,
	})
	if err != nil {
		return nil, err
	}

	var audiencePrimaryCountry *string
	var audienceOtherCountries []string
	var audienceAgeRanges []string
	var audienceLanguages []string

	if input.TargetAudience != nil {
		audiencePrimaryCountry = &input.TargetAudience.PrimaryCountry
		audienceOtherCountries = nonNilStrings(input.TargetAudience.OtherCountries)
		audienceAgeRanges = nonNilStrings(input.TargetAudience.AgeRanges)
		audienceLanguages = nonNilStrings(input.TargetAudience.Languages)
	}

	err = q.CreateBusinessDetails(ctx, sqlc.CreateBusinessDetailsParams{
		ProfileID:               profile.ID,
		Industry:                input.Industry,
		BusinessType:            input.BusinessType,
		Website:                 input.Website,
		CompanySize:             input.CompanySize,
		ContactRole:             input.ContactRole,
		Goals:                   nonNilStrings(input.Goals),
		TargetPrimaryCountry:    audiencePrimaryCountry,
		TargetOtherCountries:    audienceOtherCountries,
		TargetAgeRanges:         audienceAgeRanges,
		TargetLanguages:         audienceLanguages,
		PreferredPlatforms:      nonNilStrings(input.PreferredPlatforms),
		PreferredNiches:         nonNilStrings(input.PreferredNiches),
		PreferredContentFormats: nonNilStrings(input.PreferredContentFormats),
	})
	if err != nil {
		return nil, err
	}

	// The creator is the first active member with the owner role, so
	// membership is authoritative for every business from creation.
	if err := q.CreateBusinessOwnerMember(ctx, sqlc.CreateBusinessOwnerMemberParams{
		ProfileID: profile.ID,
		ID:        parsedUserID,
	}); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	return r.GetByID(ctx, userID, uuid.UUID(profile.ID.Bytes).String())
}

func (r *BusinessRepository) GetByID(
	ctx context.Context,
	userID string,
	businessID string,
) (*models.BusinessProfile, error) {
	parsedUserID, err := parseUUID(userID)
	if err != nil {
		return nil, err
	}

	parsedBusinessID, err := parseUUID(businessID)
	if err != nil {
		return nil, err
	}

	row, err := r.queries.GetBusinessProfileForMember(ctx, sqlc.GetBusinessProfileForMemberParams{
		ID:     parsedBusinessID,
		UserID: parsedUserID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrBusinessProfileNotFound
		}
		return nil, err
	}

	return mapBusinessProfile(row.Profile, row.BusinessProfile, row.MemberRole), nil
}

func (r *BusinessRepository) ListByUserID(
	ctx context.Context,
	userID string,
) ([]models.BusinessProfile, error) {
	parsedUserID, err := parseUUID(userID)
	if err != nil {
		return nil, err
	}

	rows, err := r.queries.ListBusinessProfilesByUserID(ctx, parsedUserID)
	if err != nil {
		return nil, err
	}

	profiles := make([]models.BusinessProfile, 0, len(rows))
	for _, row := range rows {
		profiles = append(profiles, *mapBusinessProfile(row.Profile, row.BusinessProfile, row.MemberRole))
	}

	return profiles, nil
}

func mapBusinessProfile(
	profile sqlc.Profile,
	details sqlc.BusinessProfile,
	memberRole string,
) *models.BusinessProfile {
	var audience *models.BusinessTargetAudience
	if details.TargetPrimaryCountry != nil {
		audience = &models.BusinessTargetAudience{
			PrimaryCountry: *details.TargetPrimaryCountry,
			OtherCountries: nonNilStrings(details.TargetOtherCountries),
			AgeRanges:      nonNilStrings(details.TargetAgeRanges),
			Languages:      nonNilStrings(details.TargetLanguages),
		}
	}

	return &models.BusinessProfile{
		ID:                         uuid.UUID(profile.ID.Bytes),
		ProfileType:                profile.ProfileType,
		DisplayName:                profile.DisplayName,
		Bio:                        profile.Bio,
		Country:                    profile.Country,
		City:                       profile.City,
		Timezone:                   profile.Timezone,
		Status:                     profile.Status,
		OnboardingCompletedAt:      nullableTime(profile.OnboardingCompletedAt),
		VerificationTier:           int(details.VerificationTier),
		TierUpdatedAt:              nullableTime(details.TierUpdatedAt),
		RepresentativeVerifiedAt:   nullableTime(details.RepresentativeVerifiedAt),
		RepresentativeKYCExpiresAt: nullableTime(details.RepresentativeKycExpiresAt),
		RepresentativeVerifiedBy:   nullableUUID(details.RepresentativeVerifiedBy),
		RepresentativeRole:         details.RepresentativeRole,
		MemberRole:                 memberRole,
		BusinessVerifiedAt:         nullableTime(details.BusinessVerifiedAt),
		BusinessVerifiedBy:         nullableUUID(details.BusinessVerifiedBy),
		BusinessVerifiedRole:       details.BusinessVerifiedRole,
		BusinessLegalName:          details.BusinessLegalName,
		BusinessRegistrationNumber: details.BusinessRegistrationNumber,
		BusinessRegistryCountry:    details.BusinessRegistryCountry,
		BusinessRegistryStatus:     details.BusinessRegistryStatus,
		Industry:                   details.Industry,
		BusinessType:               details.BusinessType,
		Website:                    details.Website,
		CompanySize:                details.CompanySize,
		ContactRole:                details.ContactRole,
		Goals:                      nonNilStrings(details.Goals),
		TargetAudience:             audience,
		Preferences: models.BusinessPreferences{
			Platforms:      nonNilStrings(details.PreferredPlatforms),
			Niches:         nonNilStrings(details.PreferredNiches),
			ContentFormats: nonNilStrings(details.PreferredContentFormats),
		},
		CreatedAt: profile.CreatedAt.Time,
		UpdatedAt: profile.UpdatedAt.Time,
	}
}
