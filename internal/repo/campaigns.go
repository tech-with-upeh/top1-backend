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
	ErrCampaignNotFound           = errors.New("campaign not found")
	ErrCampaignStateConflict      = errors.New("campaign state does not allow this operation")
	ErrCampaignAwardNotFound      = errors.New("campaign award not found")
	ErrCampaignAwardDuplicateKey  = errors.New("campaign award idempotency key already exists")
	ErrCampaignAllocationExceeded = errors.New("campaign allocation would exceed funded budget")
)

type CampaignRepository struct {
	pool    *pgxpool.Pool
	queries *sqlc.Queries
}

func NewCampaignRepository(pool *pgxpool.Pool) *CampaignRepository {
	return &CampaignRepository{
		pool:    pool,
		queries: sqlc.New(pool),
	}
}

func (r *CampaignRepository) CreateCampaign(
	ctx context.Context,
	campaign *models.Campaign,
) (*models.Campaign, error) {
	id := campaign.ID
	if id == uuid.Nil() {
		id = uuid.New()
	}
	row, err := r.queries.CreateCampaign(ctx, sqlc.CreateCampaignParams{
		ID:          toPGUUID(id),
		OwnerUserID: toPGUUID(campaign.OwnerUserID),
		Title:       campaign.Title,
		Description: campaign.Description,
		Currency:    campaign.Currency,
		BudgetMinor: campaign.BudgetMinor,
	})
	if err != nil {
		return nil, err
	}
	mapped := mapCampaign(row)
	return &mapped, nil
}

func (r *CampaignRepository) GetCampaignByID(
	ctx context.Context,
	id uuid.UUID,
) (*models.Campaign, error) {
	row, err := r.queries.GetCampaignByID(ctx, toPGUUID(id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCampaignNotFound
		}
		return nil, err
	}
	mapped := mapCampaign(row)
	return &mapped, nil
}

func (r *CampaignRepository) ListCampaignsByOwner(
	ctx context.Context,
	ownerUserID uuid.UUID,
	limit int,
	offset int,
) ([]models.Campaign, error) {
	rows, err := r.queries.ListCampaignsByOwner(ctx, sqlc.ListCampaignsByOwnerParams{
		OwnerUserID: toPGUUID(ownerUserID),
		Limit:       int32(limit),
		Offset:      int32(offset),
	})
	if err != nil {
		return nil, err
	}
	campaigns := make([]models.Campaign, 0, len(rows))
	for _, row := range rows {
		campaigns = append(campaigns, mapCampaign(row))
	}
	return campaigns, nil
}

func (r *CampaignRepository) MarkCampaignFunded(
	ctx context.Context,
	id uuid.UUID,
) (*models.Campaign, error) {
	row, err := r.queries.MarkCampaignFunded(ctx, toPGUUID(id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCampaignStateConflict
		}
		return nil, err
	}
	mapped := mapCampaign(row)
	return &mapped, nil
}

func (r *CampaignRepository) ClaimCampaignRefund(
	ctx context.Context,
	id uuid.UUID,
) (*models.Campaign, error) {
	row, err := r.queries.ClaimCampaignRefund(ctx, toPGUUID(id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCampaignStateConflict
		}
		return nil, err
	}
	mapped := mapCampaign(row)
	return &mapped, nil
}

func (r *CampaignRepository) MarkCampaignClosed(
	ctx context.Context,
	id uuid.UUID,
) (*models.Campaign, error) {
	row, err := r.queries.MarkCampaignClosed(ctx, toPGUUID(id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCampaignStateConflict
		}
		return nil, err
	}
	mapped := mapCampaign(row)
	return &mapped, nil
}

func (r *CampaignRepository) ReleaseCampaignAllocated(
	ctx context.Context,
	id uuid.UUID,
	amountMinor int64,
) (bool, error) {
	rows, err := r.queries.ReleaseCampaignAllocated(
		ctx,
		sqlc.ReleaseCampaignAllocatedParams{
			ID:             toPGUUID(id),
			AllocatedMinor: amountMinor,
		},
	)
	if err != nil {
		return false, err
	}
	return rows > 0, nil
}

// ReserveCampaignAward atomically creates a pending award and increments the
// campaign's allocated amount so concurrent awards cannot over-allocate.
func (r *CampaignRepository) ReserveCampaignAward(
	ctx context.Context,
	award *models.CampaignAward,
) (*models.CampaignAward, error) {
	id := award.ID
	if id == uuid.Nil() {
		id = uuid.New()
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	q := r.queries.WithTx(tx)
	row, err := q.CreateCampaignAward(ctx, sqlc.CreateCampaignAwardParams{
		ID:             toPGUUID(id),
		CampaignID:     toPGUUID(award.CampaignID),
		CreatorUserID:  toPGUUID(award.CreatorUserID),
		Currency:       award.Currency,
		AmountMinor:    award.AmountMinor,
		IdempotencyKey: award.IdempotencyKey,
	})
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrCampaignAwardDuplicateKey
		}
		return nil, err
	}

	if _, err := q.IncrementCampaignAllocated(ctx, sqlc.IncrementCampaignAllocatedParams{
		ID:             toPGUUID(award.CampaignID),
		AllocatedMinor: award.AmountMinor,
	}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCampaignAllocationExceeded
		}
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	mapped := mapCampaignAward(row)
	return &mapped, nil
}

func (r *CampaignRepository) GetCampaignAwardByID(
	ctx context.Context,
	id uuid.UUID,
) (*models.CampaignAward, error) {
	row, err := r.queries.GetCampaignAwardByID(ctx, toPGUUID(id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCampaignAwardNotFound
		}
		return nil, err
	}
	mapped := mapCampaignAward(row)
	return &mapped, nil
}

func (r *CampaignRepository) GetCampaignAwardByCampaignAndKey(
	ctx context.Context,
	campaignID uuid.UUID,
	idempotencyKey string,
) (*models.CampaignAward, error) {
	row, err := r.queries.GetCampaignAwardByCampaignAndKey(
		ctx,
		sqlc.GetCampaignAwardByCampaignAndKeyParams{
			CampaignID:     toPGUUID(campaignID),
			IdempotencyKey: &idempotencyKey,
		},
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCampaignAwardNotFound
		}
		return nil, err
	}
	mapped := mapCampaignAward(row)
	return &mapped, nil
}

func (r *CampaignRepository) ListCampaignAwardsByCampaign(
	ctx context.Context,
	campaignID uuid.UUID,
	limit int,
	offset int,
) ([]models.CampaignAward, error) {
	rows, err := r.queries.ListCampaignAwardsByCampaign(
		ctx,
		sqlc.ListCampaignAwardsByCampaignParams{
			CampaignID: toPGUUID(campaignID),
			Limit:      int32(limit),
			Offset:     int32(offset),
		},
	)
	if err != nil {
		return nil, err
	}
	awards := make([]models.CampaignAward, 0, len(rows))
	for _, row := range rows {
		awards = append(awards, mapCampaignAward(row))
	}
	return awards, nil
}

func (r *CampaignRepository) MarkCampaignAwardReleased(
	ctx context.Context,
	id uuid.UUID,
	ledgerTransactionID uuid.UUID,
) (*models.CampaignAward, error) {
	row, err := r.queries.MarkCampaignAwardReleased(
		ctx,
		sqlc.MarkCampaignAwardReleasedParams{
			ID:                  toPGUUID(id),
			LedgerTransactionID: toPGUUID(ledgerTransactionID),
		},
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCampaignStateConflict
		}
		return nil, err
	}
	mapped := mapCampaignAward(row)
	return &mapped, nil
}

func (r *CampaignRepository) MarkCampaignAwardFailed(
	ctx context.Context,
	id uuid.UUID,
	reason string,
) (bool, error) {
	reason = strings.TrimSpace(reason)
	rows, err := r.queries.MarkCampaignAwardFailed(
		ctx,
		sqlc.MarkCampaignAwardFailedParams{
			ID:            toPGUUID(id),
			FailureReason: &reason,
		},
	)
	if err != nil {
		return false, err
	}
	return rows > 0, nil
}

func mapCampaign(row sqlc.Campaign) models.Campaign {
	return models.Campaign{
		ID:             uuid.UUID(row.ID.Bytes),
		OwnerUserID:    uuid.UUID(row.OwnerUserID.Bytes),
		Title:          row.Title,
		Description:    row.Description,
		Currency:       row.Currency,
		BudgetMinor:    row.BudgetMinor,
		Status:         row.Status,
		FundedMinor:    row.FundedMinor,
		AllocatedMinor: row.AllocatedMinor,
		RefundedMinor:  row.RefundedMinor,
		CreatedAt:      row.CreatedAt.Time,
		UpdatedAt:      row.UpdatedAt.Time,
	}
}

func mapCampaignAward(row sqlc.CampaignAward) models.CampaignAward {
	return models.CampaignAward{
		ID:                  uuid.UUID(row.ID.Bytes),
		CampaignID:          uuid.UUID(row.CampaignID.Bytes),
		CreatorUserID:       uuid.UUID(row.CreatorUserID.Bytes),
		Currency:            row.Currency,
		AmountMinor:         row.AmountMinor,
		Status:              row.Status,
		LedgerTransactionID: nullableUUID(row.LedgerTransactionID),
		FailureReason:       row.FailureReason,
		ReleasedAt:          nullableTime(row.ReleasedAt),
		CreatedAt:           row.CreatedAt.Time,
		UpdatedAt:           row.UpdatedAt.Time,
		IdempotencyKey:      row.IdempotencyKey,
	}
}
