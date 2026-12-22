package repo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"time"
	"uuid"

	"top1/internal/db/sqlc"
	"top1/internal/models"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrCreatorReviewNotFound       = errors.New("creator review not found")
	ErrCreatorReviewAlreadyDecided = errors.New("creator review has already been decided")
	ErrCreatorReviewNotReady       = errors.New("creator review is not ready for a decision")
	ErrCreatorReviewNotDue         = errors.New("creator review auto decision is not due yet")
	ErrCreatorReviewNotFetching    = errors.New("creator review is not awaiting enrichment")
)

type CreatorReviewRepository struct {
	pool    *pgxpool.Pool
	queries *sqlc.Queries
}

func NewCreatorReviewRepository(pool *pgxpool.Pool) *CreatorReviewRepository {
	return &CreatorReviewRepository{
		pool:    pool,
		queries: sqlc.New(pool),
	}
}

func (r *CreatorReviewRepository) GetByID(
	ctx context.Context,
	reviewID uuid.UUID,
) (*models.CreatorReview, error) {
	row, err := r.queries.GetCreatorReviewByID(ctx, toPGUUID(reviewID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCreatorReviewNotFound
		}
		return nil, err
	}

	return mapCreatorReview(row)
}

func (r *CreatorReviewRepository) GetLatestByProfileID(
	ctx context.Context,
	profileID uuid.UUID,
) (*models.CreatorReview, error) {
	row, err := r.queries.GetLatestCreatorReviewByProfileID(ctx, toPGUUID(profileID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCreatorReviewNotFound
		}
		return nil, err
	}

	return mapCreatorReview(row)
}

func (r *CreatorReviewRepository) GetActiveByProfileID(
	ctx context.Context,
	profileID uuid.UUID,
) (*models.CreatorReview, error) {
	row, err := r.queries.GetActiveCreatorReviewByProfileID(ctx, toPGUUID(profileID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCreatorReviewNotFound
		}
		return nil, err
	}

	return mapCreatorReview(row)
}

func (r *CreatorReviewRepository) SaveSignals(
	ctx context.Context,
	reviewID uuid.UUID,
	signals *models.CreatorReviewSignals,
) error {
	encoded, err := marshalSignals(signals)
	if err != nil {
		return err
	}

	return r.queries.UpdateCreatorReviewSignals(ctx, sqlc.UpdateCreatorReviewSignalsParams{
		ID:      toPGUUID(reviewID),
		Signals: encoded,
	})
}

func (r *CreatorReviewRepository) SetLastError(
	ctx context.Context,
	reviewID uuid.UUID,
	message *string,
) error {
	return r.queries.SetCreatorReviewLastError(ctx, sqlc.SetCreatorReviewLastErrorParams{
		ID:        toPGUUID(reviewID),
		LastError: message,
	})
}

type CompleteEnrichmentParams struct {
	ReviewID     uuid.UUID
	Status       string
	Score        *int
	Tier         *string
	Signals      *models.CreatorReviewSignals
	LastError    *string
	FetchedAt    time.Time
	AutoDecideAt *time.Time
}

// CompleteEnrichment moves a fetching review to pending_review or
// needs_manual_review. It only succeeds once; a concurrent duplicate gets
// ErrCreatorReviewNotFetching.
func (r *CreatorReviewRepository) CompleteEnrichment(
	ctx context.Context,
	params CompleteEnrichmentParams,
) (*models.CreatorReview, error) {
	encoded, err := marshalSignals(params.Signals)
	if err != nil {
		return nil, err
	}

	var score *int32
	if params.Score != nil {
		value := int32(*params.Score)
		score = &value
	}

	var autoDecideAt pgtype.Timestamptz
	if params.AutoDecideAt != nil {
		autoDecideAt = pgtype.Timestamptz{Time: *params.AutoDecideAt, Valid: true}
	}

	row, err := r.queries.CompleteCreatorReviewEnrichment(ctx, sqlc.CompleteCreatorReviewEnrichmentParams{
		ID:           toPGUUID(params.ReviewID),
		Status:       params.Status,
		Score:        score,
		Tier:         params.Tier,
		Signals:      encoded,
		LastError:    params.LastError,
		FetchedAt:    pgtype.Timestamptz{Time: params.FetchedAt, Valid: true},
		AutoDecideAt: autoDecideAt,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCreatorReviewNotFetching
		}
		return nil, err
	}

	return mapCreatorReview(row)
}

// FlagForManualReview moves a pending_review that cannot be auto-decided
// (for example a missing score) into needs_manual_review.
func (r *CreatorReviewRepository) FlagForManualReview(
	ctx context.Context,
	reviewID uuid.UUID,
	reason string,
) (*models.CreatorReview, error) {
	row, err := r.queries.FlagCreatorReviewForManualReview(ctx, sqlc.FlagCreatorReviewForManualReviewParams{
		ID:        toPGUUID(reviewID),
		LastError: &reason,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCreatorReviewNotReady
		}
		return nil, err
	}

	return mapCreatorReview(row)
}

// DecideByHuman approves or rejects a review as an admin. The review status
// update and the profile status change commit atomically; the conditional
// WHERE guarantees only the first decision wins.
func (r *CreatorReviewRepository) DecideByHuman(
	ctx context.Context,
	reviewID uuid.UUID,
	decision string,
	adminID uuid.UUID,
	reason *string,
) (*models.CreatorReview, error) {
	return r.decide(ctx, reviewID, decision, adminID, reason, false)
}

// DecideAutomatically applies the deadline decision. It only succeeds when
// the review is still pending_review and auto_decide_at has passed.
func (r *CreatorReviewRepository) DecideAutomatically(
	ctx context.Context,
	reviewID uuid.UUID,
	decision string,
	reason string,
) (*models.CreatorReview, error) {
	return r.decide(ctx, reviewID, decision, uuid.Nil(), &reason, true)
}

func (r *CreatorReviewRepository) decide(
	ctx context.Context,
	reviewID uuid.UUID,
	decision string,
	adminID uuid.UUID,
	reason *string,
	auto bool,
) (*models.CreatorReview, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	q := r.queries.WithTx(tx)

	var row sqlc.CreatorReview

	if auto {
		row, err = q.AutoDecideCreatorReview(ctx, sqlc.AutoDecideCreatorReviewParams{
			ID:             toPGUUID(reviewID),
			Status:         decision,
			DecisionReason: reason,
		})
	} else {
		row, err = q.DecideCreatorReviewByHuman(ctx, sqlc.DecideCreatorReviewByHumanParams{
			ID:             toPGUUID(reviewID),
			Status:         decision,
			DecidedBy:      toPGUUID(adminID),
			DecisionReason: reason,
		})
	}

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, classifyDecisionFailure(ctx, q, reviewID, auto)
		}
		return nil, err
	}

	profileStatus := "archived"
	if decision == models.CreatorReviewApproved {
		profileStatus = "active"
	}

	if _, err := q.UpdateProfileStatus(ctx, sqlc.UpdateProfileStatusParams{
		ID:     row.ProfileID,
		Status: profileStatus,
	}); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	return mapCreatorReview(row)
}

func classifyDecisionFailure(
	ctx context.Context,
	q *sqlc.Queries,
	reviewID uuid.UUID,
	auto bool,
) error {
	current, err := q.GetCreatorReviewByID(ctx, toPGUUID(reviewID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrCreatorReviewNotFound
		}
		return err
	}

	switch current.Status {
	case models.CreatorReviewApproved, models.CreatorReviewRejected:
		return ErrCreatorReviewAlreadyDecided
	case models.CreatorReviewFetching:
		return ErrCreatorReviewNotReady
	case models.CreatorReviewPendingReview:
		if auto {
			if !current.AutoDecideAt.Valid || current.AutoDecideAt.Time.After(time.Now()) {
				return ErrCreatorReviewNotDue
			}
		}
	}

	return ErrCreatorReviewNotReady
}

func (r *CreatorReviewRepository) List(
	ctx context.Context,
	status *string,
	limit int,
	offset int,
) ([]models.CreatorReviewListItem, error) {
	rows, err := r.queries.ListCreatorReviews(ctx, sqlc.ListCreatorReviewsParams{
		Limit:  int32(limit),
		Offset: int32(offset),
		Status: status,
	})
	if err != nil {
		return nil, err
	}

	items := make([]models.CreatorReviewListItem, 0, len(rows))
	for _, row := range rows {
		items = append(items, mapCreatorReviewListItem(row))
	}

	return items, nil
}

func (r *CreatorReviewRepository) GetDetail(
	ctx context.Context,
	reviewID uuid.UUID,
) (*models.CreatorReviewDetail, error) {
	review, err := r.GetByID(ctx, reviewID)
	if err != nil {
		return nil, err
	}

	profileRow, err := r.queries.GetCreatorReviewProfileByID(ctx, toPGUUID(review.ProfileID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCreatorReviewNotFound
		}
		return nil, err
	}

	accountRows, err := r.queries.ListCreatorSocialAccounts(ctx, toPGUUID(review.ProfileID))
	if err != nil {
		return nil, err
	}

	accounts := make([]models.CreatorSocialAccount, 0, len(accountRows))
	for _, account := range accountRows {
		accounts = append(accounts, mapCreatorSocialAccount(account))
	}

	return &models.CreatorReviewDetail{
		Review: *review,
		Profile: models.CreatorReviewProfile{
			ID:                    uuid.UUID(profileRow.ID.Bytes),
			UserID:                uuid.UUID(profileRow.UserID.Bytes),
			DisplayName:           profileRow.DisplayName,
			Country:               profileRow.Country,
			Status:                profileRow.Status,
			OnboardingCompletedAt: nullableTime(profileRow.OnboardingCompletedAt),
			CreatedAt:             profileRow.CreatedAt.Time,
		},
		SocialAccounts: accounts,
	}, nil
}

func (r *CreatorReviewRepository) ListOverdue(
	ctx context.Context,
	limit int,
) ([]models.CreatorReview, error) {
	rows, err := r.queries.ListOverdueCreatorReviews(ctx, int32(limit))
	if err != nil {
		return nil, err
	}

	return mapCreatorReviews(rows)
}

func (r *CreatorReviewRepository) ListStaleFetching(
	ctx context.Context,
	olderThan time.Duration,
	limit int,
) ([]models.CreatorReview, error) {
	rows, err := r.queries.ListStaleFetchingCreatorReviews(ctx, sqlc.ListStaleFetchingCreatorReviewsParams{
		Column1: olderThan.Seconds(),
		Limit:   int32(limit),
	})
	if err != nil {
		return nil, err
	}

	return mapCreatorReviews(rows)
}

func mapCreatorReviews(rows []sqlc.CreatorReview) ([]models.CreatorReview, error) {
	reviews := make([]models.CreatorReview, 0, len(rows))
	for _, row := range rows {
		review, err := mapCreatorReview(row)
		if err != nil {
			return nil, err
		}
		reviews = append(reviews, *review)
	}

	return reviews, nil
}

func mapCreatorReview(row sqlc.CreatorReview) (*models.CreatorReview, error) {
	signals, err := unmarshalSignals(row.Signals)
	if err != nil {
		return nil, err
	}

	var score *int
	if row.Score != nil {
		value := int(*row.Score)
		score = &value
	}

	var decidedBy *uuid.UUID
	if row.DecidedBy.Valid {
		id := uuid.UUID(row.DecidedBy.Bytes)
		decidedBy = &id
	}

	return &models.CreatorReview{
		ID:             uuid.UUID(row.ID.Bytes),
		ProfileID:      uuid.UUID(row.ProfileID.Bytes),
		UserID:         uuid.UUID(row.UserID.Bytes),
		Status:         row.Status,
		Score:          score,
		Tier:           row.Tier,
		Signals:        signals,
		LastError:      row.LastError,
		FetchedAt:      nullableTime(row.FetchedAt),
		AutoDecideAt:   nullableTime(row.AutoDecideAt),
		DecidedAt:      nullableTime(row.DecidedAt),
		DecisionSource: row.DecisionSource,
		DecidedBy:      decidedBy,
		DecisionReason: row.DecisionReason,
		CreatedAt:      row.CreatedAt.Time,
		UpdatedAt:      row.UpdatedAt.Time,
	}, nil
}

func mapCreatorReviewListItem(row sqlc.ListCreatorReviewsRow) models.CreatorReviewListItem {
	var score *int
	if row.Score != nil {
		value := int(*row.Score)
		score = &value
	}

	var decidedBy *uuid.UUID
	if row.DecidedBy.Valid {
		id := uuid.UUID(row.DecidedBy.Bytes)
		decidedBy = &id
	}

	return models.CreatorReviewListItem{
		ID:                 uuid.UUID(row.ID.Bytes),
		ProfileID:          uuid.UUID(row.ProfileID.Bytes),
		UserID:             uuid.UUID(row.UserID.Bytes),
		Status:             row.Status,
		Score:              score,
		Tier:               row.Tier,
		LastError:          row.LastError,
		FetchedAt:          nullableTime(row.FetchedAt),
		AutoDecideAt:       nullableTime(row.AutoDecideAt),
		DecidedAt:          nullableTime(row.DecidedAt),
		DecisionSource:     row.DecisionSource,
		DecidedBy:          decidedBy,
		DecisionReason:     row.DecisionReason,
		CreatedAt:          row.CreatedAt.Time,
		UpdatedAt:          row.UpdatedAt.Time,
		ProfileDisplayName: row.ProfileDisplayName,
		ProfileStatus:      row.ProfileStatus,
		ProfileCountry:     row.ProfileCountry,
	}
}

func marshalSignals(signals *models.CreatorReviewSignals) ([]byte, error) {
	if signals == nil {
		return []byte("{}"), nil
	}

	encoded, err := json.Marshal(signals)
	if err != nil {
		return nil, fmt.Errorf("encode creator review signals: %w", err)
	}

	return encoded, nil
}

func unmarshalSignals(raw []byte) (models.CreatorReviewSignals, error) {
	var signals models.CreatorReviewSignals
	if len(raw) == 0 {
		return signals, nil
	}

	if err := json.Unmarshal(raw, &signals); err != nil {
		return signals, fmt.Errorf("decode creator review signals: %w", err)
	}

	return signals, nil
}

func numericFromFloat(value float64) pgtype.Numeric {
	scaled := math.Round(value * 100)
	return pgtype.Numeric{
		Int:   big.NewInt(int64(scaled)),
		Exp:   -2,
		Valid: true,
	}
}
