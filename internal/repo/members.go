package repo

import (
	"context"
	"errors"
	"uuid"

	"top1/internal/db/sqlc"
	"top1/internal/models"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrBusinessMemberNotFound = errors.New("business member not found")
	ErrBusinessMemberExists   = errors.New("business member already exists")
)

type MemberRepository struct {
	pool    *pgxpool.Pool
	queries *sqlc.Queries
}

func NewMemberRepository(pool *pgxpool.Pool) *MemberRepository {
	return &MemberRepository{
		pool:    pool,
		queries: sqlc.New(pool),
	}
}

// Invite creates an invited membership row. The user may not have a Top1
// account yet; user_id stays null until they accept.
func (r *MemberRepository) Invite(
	ctx context.Context,
	profileID uuid.UUID,
	email string,
	role string,
	invitedBy uuid.UUID,
) (*models.BusinessMember, error) {
	row, err := r.queries.CreateBusinessMember(ctx, sqlc.CreateBusinessMemberParams{
		ProfileID: toPGUUID(profileID),
		UserID:    pgtype.UUID{},
		Email:     email,
		Role:      role,
		Status:    models.BusinessMemberStatusInvited,
		InvitedBy: toPGUUID(invitedBy),
		JoinedAt:  pgtype.Timestamptz{},
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrBusinessMemberExists
		}
		return nil, err
	}

	return mapBusinessMember(row), nil
}

func (r *MemberRepository) ListByProfileID(
	ctx context.Context,
	profileID uuid.UUID,
) ([]models.BusinessMember, error) {
	rows, err := r.queries.ListBusinessMembers(ctx, toPGUUID(profileID))
	if err != nil {
		return nil, err
	}

	members := make([]models.BusinessMember, 0, len(rows))
	for _, row := range rows {
		members = append(members, *mapBusinessMember(row))
	}

	return members, nil
}

func (r *MemberRepository) GetByID(
	ctx context.Context,
	profileID uuid.UUID,
	memberID uuid.UUID,
) (*models.BusinessMember, error) {
	row, err := r.queries.GetBusinessMemberByID(ctx, sqlc.GetBusinessMemberByIDParams{
		ID:        toPGUUID(memberID),
		ProfileID: toPGUUID(profileID),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrBusinessMemberNotFound
		}
		return nil, err
	}

	return mapBusinessMember(row), nil
}

func (r *MemberRepository) GetRole(
	ctx context.Context,
	profileID uuid.UUID,
	userID uuid.UUID,
) (string, error) {
	role, err := r.queries.GetBusinessMemberRole(ctx, sqlc.GetBusinessMemberRoleParams{
		ProfileID: toPGUUID(profileID),
		UserID:    toPGUUID(userID),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrBusinessMemberNotFound
		}
		return "", err
	}

	return role, nil
}

// Accept activates an invited membership for the matching email.
func (r *MemberRepository) Accept(
	ctx context.Context,
	profileID uuid.UUID,
	userID uuid.UUID,
	email string,
) (bool, error) {
	rows, err := r.queries.AcceptBusinessMember(ctx, sqlc.AcceptBusinessMemberParams{
		ProfileID: toPGUUID(profileID),
		UserID:    toPGUUID(userID),
		Lower:     email,
	})
	if err != nil {
		return false, err
	}

	return rows > 0, nil
}

func (r *MemberRepository) UpdateRole(
	ctx context.Context,
	profileID uuid.UUID,
	memberID uuid.UUID,
	role string,
) (bool, error) {
	rows, err := r.queries.UpdateBusinessMemberRole(ctx, sqlc.UpdateBusinessMemberRoleParams{
		ID:        toPGUUID(memberID),
		ProfileID: toPGUUID(profileID),
		Role:      role,
	})
	if err != nil {
		return false, err
	}

	return rows > 0, nil
}

func (r *MemberRepository) Remove(
	ctx context.Context,
	profileID uuid.UUID,
	memberID uuid.UUID,
) (bool, error) {
	rows, err := r.queries.RemoveBusinessMember(ctx, sqlc.RemoveBusinessMemberParams{
		ID:        toPGUUID(memberID),
		ProfileID: toPGUUID(profileID),
	})
	if err != nil {
		return false, err
	}

	return rows > 0, nil
}

func mapBusinessMember(row sqlc.BusinessMember) *models.BusinessMember {
	return &models.BusinessMember{
		ID:        uuid.UUID(row.ID.Bytes),
		ProfileID: uuid.UUID(row.ProfileID.Bytes),
		UserID:    nullableUUID(row.UserID),
		Email:     row.Email,
		Role:      row.Role,
		Status:    row.Status,
		InvitedBy: nullableUUID(row.InvitedBy),
		InvitedAt: row.InvitedAt.Time,
		JoinedAt:  nullableTime(row.JoinedAt),
		CreatedAt: row.CreatedAt.Time,
		UpdatedAt: row.UpdatedAt.Time,
	}
}

func nullableUUID(value pgtype.UUID) *uuid.UUID {
	if !value.Valid {
		return nil
	}
	parsed := uuid.UUID(value.Bytes)
	return &parsed
}
