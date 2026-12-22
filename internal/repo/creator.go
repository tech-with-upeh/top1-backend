package repo

import (
	"context"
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

type CreatorRepository struct {
	pool    *pgxpool.Pool
	queries *sqlc.Queries
}

func NewCreatorRepository(pool *pgxpool.Pool) *CreatorRepository {
	return &CreatorRepository{
		pool:    pool,
		queries: sqlc.New(pool),
	}
}

func (r *CreatorRepository) CreateOnboarding(
	ctx context.Context,
	userID string,
	input models.CreatorOnboarding,
) (*models.CreatorProfile, error) {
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

	profile, err := q.CreateProfile(ctx, sqlc.CreateProfileParams{
		UserID:      parsedUserID,
		DisplayName: input.DisplayName,
		Country:     input.Country,
		Timezone:    input.Timezone,
	})
	if err != nil {
		if isCreatorProfileUniqueViolation(err) {
			return nil, ErrCreatorProfileExists
		}
		return nil, err
	}

	var audiencePrimaryCountry *string
	var audienceOtherCountries []string
	var audienceAgeRanges []string

	if input.Audience != nil {
		audiencePrimaryCountry = &input.Audience.PrimaryCountry
		audienceOtherCountries = nonNilStrings(input.Audience.OtherCountries)
		audienceAgeRanges = nonNilStrings(input.Audience.AgeRanges)
	}

	err = q.CreateCreatorProfile(ctx, sqlc.CreateCreatorProfileParams{
		ProfileID:              profile.ID,
		ContentLanguages:       nonNilStrings(input.ContentLanguages),
		Niches:                 nonNilStrings(input.Niches),
		ContentFormats:         nonNilStrings(input.ContentFormats),
		AudiencePrimaryCountry: audiencePrimaryCountry,
		AudienceOtherCountries: audienceOtherCountries,
		AudienceAgeRanges:      audienceAgeRanges,
	})
	if err != nil {
		return nil, err
	}

	for _, account := range input.SocialAccounts {
		err = q.CreateCreatorSocialAccount(
			ctx,
			sqlc.CreateCreatorSocialAccountParams{
				ProfileID:      profile.ID,
				Platform:       account.Platform,
				Handle:         account.Handle,
				ProfileUrl:     account.ProfileURL,
				BestPosts:      nonNilStrings(account.BestPosts),
				Niches:         nonNilStrings(account.Niches),
				ContentFormats: nonNilStrings(account.ContentFormats),
			},
		)
		if err != nil {
			return nil, err
		}
	}

	if _, err := q.CreateCreatorReview(ctx, sqlc.CreateCreatorReviewParams{
		ProfileID: profile.ID,
		UserID:    parsedUserID,
	}); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	return r.GetByUserID(ctx, userID)
}

// UpdateSocialAccountMetrics stores the provider-fetched metrics for one
// social account.
func (r *CreatorRepository) UpdateSocialAccountMetrics(
	ctx context.Context,
	accountID uuid.UUID,
	followers *int64,
	averageViews *int64,
	engagementRate *float64,
	source string,
	metricsUpdatedAt time.Time,
	verifiedAt *time.Time,
	verificationMethod *string,
) error {
	var rate pgtype.Numeric
	if engagementRate != nil {
		rate = numericFromFloat(*engagementRate)
	}

	var verified pgtype.Timestamptz
	if verifiedAt != nil {
		verified = pgtype.Timestamptz{Time: *verifiedAt, Valid: true}
	}

	return r.queries.UpdateCreatorSocialAccountMetrics(ctx, sqlc.UpdateCreatorSocialAccountMetricsParams{
		ID:                 toPGUUID(accountID),
		Followers:          followers,
		AverageViews:       averageViews,
		EngagementRate:     rate,
		MetricsSource:      &source,
		MetricsUpdatedAt:   pgtype.Timestamptz{Time: metricsUpdatedAt, Valid: true},
		VerifiedAt:         verified,
		VerificationMethod: verificationMethod,
	})
}

func (r *CreatorRepository) GetByUserID(
	ctx context.Context,
	userID string,
) (*models.CreatorProfile, error) {
	parsedUserID, err := parseUUID(userID)
	if err != nil {
		return nil, err
	}

	row, err := r.queries.GetCreatorProfileByUserID(ctx, parsedUserID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCreatorProfileNotFound
		}
		return nil, err
	}

	accounts, err := r.queries.ListCreatorSocialAccounts(ctx, row.ID)
	if err != nil {
		return nil, err
	}

	profile := mapCreatorProfile(row, accounts)

	review, err := r.queries.GetActiveCreatorReviewByProfileID(ctx, row.ID)
	if err == nil {
		profile.Review = &models.CreatorReviewState{
			Status:       review.Status,
			Tier:         review.Tier,
			AutoDecideAt: nullableTime(review.AutoDecideAt),
			DecidedAt:    nullableTime(review.DecidedAt),
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	return profile, nil
}

// ListSocialAccountsByProfileID returns the social accounts attached to a
// creator profile, oldest first.
func (r *CreatorRepository) ListSocialAccountsByProfileID(
	ctx context.Context,
	profileID uuid.UUID,
) ([]models.CreatorSocialAccount, error) {
	rows, err := r.queries.ListCreatorSocialAccounts(ctx, toPGUUID(profileID))
	if err != nil {
		return nil, err
	}

	accounts := make([]models.CreatorSocialAccount, 0, len(rows))
	for _, row := range rows {
		accounts = append(accounts, mapCreatorSocialAccount(row))
	}

	return accounts, nil
}

func mapCreatorProfile(
	row sqlc.GetCreatorProfileByUserIDRow,
	accounts []sqlc.CreatorSocialAccount,
) *models.CreatorProfile {
	var audience *models.CreatorAudience

	if row.AudiencePrimaryCountry != nil {
		audience = &models.CreatorAudience{
			PrimaryCountry: *row.AudiencePrimaryCountry,
			OtherCountries: nonNilStrings(row.AudienceOtherCountries),
			AgeRanges:      nonNilStrings(row.AudienceAgeRanges),
		}
	}

	socialAccounts := make([]models.CreatorSocialAccount, 0, len(accounts))
	for _, account := range accounts {
		socialAccounts = append(
			socialAccounts,
			mapCreatorSocialAccount(account),
		)
	}

	return &models.CreatorProfile{
		ID:                    uuid.UUID(row.ID.Bytes),
		ProfileType:           row.ProfileType,
		DisplayName:           row.DisplayName,
		Bio:                   row.Bio,
		Country:               row.Country,
		City:                  row.City,
		Timezone:              row.Timezone,
		Status:                row.Status,
		OnboardingCompletedAt: nullableTime(row.OnboardingCompletedAt),
		ContentLanguages:      nonNilStrings(row.ContentLanguages),
		Niches:                nonNilStrings(row.Niches),
		ContentFormats:        nonNilStrings(row.ContentFormats),
		Audience:              audience,
		SocialAccounts:        socialAccounts,
		Availability: models.CreatorAvailability{
			Status:             row.AvailabilityStatus,
			MaxActiveCampaigns: row.MaxActiveCampaigns,
			TurnaroundDays:     row.TurnaroundDays,
			NextAvailable:      nullableDate(row.NextAvailable),
			WillingToTravel:    row.WillingToTravel,
		},
		Preferences: models.CreatorPreferences{
			SponsoredPosts:       row.AvailableForSponsoredPosts,
			BrandAmbassadorships: row.AvailableForBrandAmbassadorships,
			ProductReviews:       row.AvailableForProductReviews,
			AffiliateCampaigns:   row.AvailableForAffiliateCampaigns,
			EventAppearances:     row.AvailableForEventAppearances,
		},
		CreatedAt: row.CreatedAt.Time,
		UpdatedAt: row.UpdatedAt.Time,
	}
}

func mapCreatorSocialAccount(
	row sqlc.CreatorSocialAccount,
) models.CreatorSocialAccount {
	account := models.CreatorSocialAccount{
		ID:                 uuid.UUID(row.ID.Bytes),
		Platform:           row.Platform,
		Handle:             row.Handle,
		ProfileURL:         row.ProfileUrl,
		BestPosts:          nonNilStrings(row.BestPosts),
		Niches:             nonNilStrings(row.Niches),
		ContentFormats:     nonNilStrings(row.ContentFormats),
		Followers:          row.Followers,
		AverageViews:       row.AverageViews,
		MetricsSource:      row.MetricsSource,
		MetricsUpdatedAt:   nullableTime(row.MetricsUpdatedAt),
		VerifiedAt:         nullableTime(row.VerifiedAt),
		VerificationMethod: row.VerificationMethod,
		CreatedAt:          row.CreatedAt.Time,
		UpdatedAt:          row.UpdatedAt.Time,
	}

	if row.EngagementRate.Valid {
		value, err := row.EngagementRate.Float64Value()
		if err == nil && value.Valid {
			rate := value.Float64
			account.EngagementRate = &rate
		}
	}

	return account
}

func isCreatorProfileUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		if pgErr.ConstraintName == "profiles_one_creator_per_user" {
			return true
		}
	}

	return strings.Contains(err.Error(), "profiles_one_creator_per_user")
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func nullableDate(value pgtype.Date) *time.Time {
	if !value.Valid {
		return nil
	}

	t := value.Time
	return &t
}
