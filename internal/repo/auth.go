package repo

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"time"
	"uuid"

	"top1/internal/db/sqlc"
	"top1/internal/models"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type AuthRepository struct {
	pool    *pgxpool.Pool
	queries *sqlc.Queries
}

func NewAuthRepository(pool *pgxpool.Pool) *AuthRepository {
	return &AuthRepository{
		pool:    pool,
		queries: sqlc.New(pool),
	}
}

var ErrInvalidOrExpiredCode = errors.New("invalid or expired verification code")

type RefreshTokenState struct {
	ID        uuid.UUID
	FamilyID  uuid.UUID
	RevokedAt *time.Time
	ExpiresAt time.Time
}

// CreateWithVerification creates a user and their email verification
// record within a single transaction.
func (r *AuthRepository) CreateWithVerification(
	ctx context.Context,
	user *models.User,
	verification *models.EmailVerification,
) (*models.User, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	q := r.queries.WithTx(tx)

	created, err := q.CreateUser(ctx, sqlc.CreateUserParams{
		FirstName:    user.FirstName,
		LastName:     user.LastName,
		Email:        user.Email,
		PasswordHash: user.PasswordHash,
		PhoneNumber:  user.PhoneNumber,
		Nationality:  user.Nationality,
		Active:       &user.Active,
		Verified:     &user.Verified,
	})
	if err != nil {
		return nil, err
	}

	verification.UserID = uuid.UUID(created.ID.Bytes)

	// Every user starts with one policy wallet in their nationality base
	// currency. Creating it inside the signup transaction guarantees an account
	// never exists without its wallet.
	if err := ensureUserWalletTx(
		ctx,
		q,
		uuid.UUID(created.ID.Bytes),
		models.BaseCurrencyForNationality(created.Nationality),
	); err != nil {
		return nil, err
	}

	err = q.CreateEmailVerification(ctx, sqlc.CreateEmailVerificationParams{
		UserID:    created.ID,
		OtpHash:   verification.OTPHash,
		TokenHash: verification.TokenHash,
		ExpiresAt: pgtype.Timestamptz{
			Time:  verification.ExpiresAt,
			Valid: true,
		},
	})
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	return mapCreatedUser(created), nil
}

func (r *AuthRepository) GetEmailVerificationByUserID(
	ctx context.Context,
	userID string,
) (*models.EmailVerification, error) {
	id, err := parseUUID(userID)
	if err != nil {
		return nil, err
	}

	verification, err := r.queries.GetEmailVerificationByUserID(ctx, id)
	if err != nil {
		return nil, err
	}

	return mapEmailVerification(verification), nil
}

func (r *AuthRepository) GetUserByEmail(
	ctx context.Context,
	email string,
) (*models.User, error) {
	row, err := r.queries.GetUserByEmail(ctx, email)
	if err != nil {
		return nil, err
	}

	return mapUser(
		row.ID,
		row.FirstName,
		row.LastName,
		row.Email,
		row.PasswordHash,
		row.PhoneNumber,
		row.Nationality,
		row.Active,
		row.Verified,
		row.CreatedAt,
		row.UpdatedAt,
	), nil
}

// MarkEmailVerified marks the verification record as used and activates the
// user in one transaction. The caller is responsible for comparing the
// submitted OTP/token in constant time first.
func (r *AuthRepository) MarkEmailVerified(
	ctx context.Context,
	userID string,
) error {
	id, err := parseUUID(userID)
	if err != nil {
		return err
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	q := r.queries.WithTx(tx)

	_, err = q.MarkEmailVerified(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrInvalidOrExpiredCode
	}
	if err != nil {
		return err
	}

	if err := q.ActivateVerifiedUser(ctx, id); err != nil {
		return err
	}

	return tx.Commit(ctx)
}

func (r *AuthRepository) IncrementVerificationAttempts(
	ctx context.Context,
	userID string,
	maxAttempts int32,
) (int32, *time.Time, error) {
	id, err := parseUUID(userID)
	if err != nil {
		return 0, nil, err
	}

	row, err := r.queries.IncrementVerificationAttempts(
		ctx,
		sqlc.IncrementVerificationAttemptsParams{
			UserID:   id,
			Attempts: maxAttempts,
		},
	)
	if err != nil {
		return 0, nil, err
	}

	return row.Attempts, nullableTime(row.LockedUntil), nil
}

func (r *AuthRepository) UpdateEmailVerification(
	ctx context.Context,
	userID string,
	otpHash string,
	tokenHash string,
	expiresAt time.Time,
) error {
	parsedID, err := uuid.Parse(userID)
	if err != nil {
		return err
	}

	rows, err := r.queries.UpdateEmailVerification(
		ctx,
		sqlc.UpdateEmailVerificationParams{
			UserID: pgtype.UUID{
				Bytes: parsedID,
				Valid: true,
			},
			OtpHash:   otpHash,
			TokenHash: tokenHash,
			ExpiresAt: pgtype.Timestamptz{
				Time:  expiresAt,
				Valid: true,
			},
		},
	)
	if err != nil {
		return err
	}

	if rows == "" {
		return pgx.ErrNoRows
	}

	return nil
}

func (r *AuthRepository) CreateRefreshToken(
	ctx context.Context,
	userID string,
	tokenHash string,
	familyID string,
	expiresAt time.Time,
) error {
	id, err := parseUUID(userID)
	if err != nil {
		return err
	}

	family, err := parseUUID(familyID)
	if err != nil {
		return err
	}

	return r.queries.CreateRefreshToken(ctx, sqlc.CreateRefreshTokenParams{
		UserID:    id,
		TokenHash: tokenHash,
		FamilyID:  family,
		ExpiresAt: pgtype.Timestamptz{
			Time:  expiresAt,
			Valid: true,
		},
	})
}

func (r *AuthRepository) RotateRefreshToken(
	ctx context.Context,
	userID string,
	oldTokenHash string,
	newTokenHash string,
	familyID string,
	newExpiresAt time.Time,
) error {
	id, err := parseUUID(userID)
	if err != nil {
		return err
	}

	family, err := parseUUID(familyID)
	if err != nil {
		return err
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	q := r.queries.WithTx(tx)

	_, err = q.RevokeRefreshToken(ctx, sqlc.RevokeRefreshTokenParams{
		UserID:    id,
		TokenHash: oldTokenHash,
	})
	if err != nil {
		return err
	}

	err = q.InsertRefreshToken(ctx, sqlc.InsertRefreshTokenParams{
		UserID:    id,
		TokenHash: newTokenHash,
		FamilyID:  family,
		ExpiresAt: pgtype.Timestamptz{
			Time:  newExpiresAt,
			Valid: true,
		},
	})
	if err != nil {
		return err
	}

	return tx.Commit(ctx)
}

func (r *AuthRepository) GetRefreshTokenByHash(
	ctx context.Context,
	userID string,
	tokenHash string,
) (*RefreshTokenState, error) {
	id, err := parseUUID(userID)
	if err != nil {
		return nil, err
	}

	row, err := r.queries.GetRefreshTokenByHash(
		ctx,
		sqlc.GetRefreshTokenByHashParams{
			UserID:    id,
			TokenHash: tokenHash,
		},
	)
	if err != nil {
		return nil, err
	}

	return &RefreshTokenState{
		ID:        uuid.UUID(row.ID.Bytes),
		FamilyID:  uuid.UUID(row.FamilyID.Bytes),
		RevokedAt: nullableTime(row.RevokedAt),
		ExpiresAt: row.ExpiresAt.Time,
	}, nil
}

func (r *AuthRepository) RevokeRefreshTokenFamily(
	ctx context.Context,
	familyID string,
) (int64, error) {
	family, err := parseUUID(familyID)
	if err != nil {
		return 0, err
	}

	return r.queries.RevokeRefreshTokenFamily(ctx, family)
}

func (r *AuthRepository) RevokeAllRefreshTokensForUser(
	ctx context.Context,
	userID string,
) (int64, error) {
	id, err := parseUUID(userID)
	if err != nil {
		return 0, err
	}

	return r.queries.RevokeAllRefreshTokensForUser(ctx, id)
}

func (r *AuthRepository) RevokeRefreshToken(
	ctx context.Context,
	userID string,
	tokenHash string,
) error {
	id, err := parseUUID(userID)
	if err != nil {
		return err
	}

	rowsAffected, err := r.queries.RevokeRefreshTokenByHash(
		ctx,
		sqlc.RevokeRefreshTokenByHashParams{
			UserID:    id,
			TokenHash: tokenHash,
		},
	)
	if err != nil {
		return err
	}

	if rowsAffected == 0 {
		return ErrRefreshTokenNotFound
	}

	return nil
}

func (r *AuthRepository) GetUserByID(
	ctx context.Context,
	id string,
) (*models.User, error) {
	userID, err := parseUUID(id)
	if err != nil {
		return nil, err
	}

	row, err := r.queries.GetUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}

	return mapUser(
		row.ID,
		row.FirstName,
		row.LastName,
		row.Email,
		row.PasswordHash,
		row.PhoneNumber,
		row.Nationality,
		row.Active,
		row.Verified,
		row.CreatedAt,
		row.UpdatedAt,
	), nil
}

func (r *AuthRepository) UpdateUserPassword(
	ctx context.Context,
	userID string,
	passwordHash string,
) error {
	id, err := parseUUID(userID)
	if err != nil {
		return err
	}

	return r.queries.UpdateUserPassword(ctx, sqlc.UpdateUserPasswordParams{
		ID:           id,
		PasswordHash: passwordHash,
	})
}

func (r *AuthRepository) ClaimWelcomeEmail(
	ctx context.Context,
	userID string,
) (bool, error) {
	id, err := parseUUID(userID)
	if err != nil {
		return false, err
	}

	_, err = r.queries.ClaimWelcomeEmail(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	return true, nil
}

func (r *AuthRepository) ReleaseWelcomeEmail(
	ctx context.Context,
	userID string,
) error {
	id, err := parseUUID(userID)
	if err != nil {
		return err
	}

	return r.queries.ReleaseWelcomeEmail(ctx, id)
}

func (r *AuthRepository) CreatePasswordReset(
	ctx context.Context,
	userID string,
	tokenHash string,
	expiresAt time.Time,
) (string, error) {
	id, err := parseUUID(userID)
	if err != nil {
		return "", err
	}

	// Only the newest reset link should be valid.
	if _, err := r.queries.RevokeUnusedPasswordResetsForUser(ctx, id); err != nil {
		return "", err
	}

	resetID, err := r.queries.CreatePasswordReset(
		ctx,
		sqlc.CreatePasswordResetParams{
			UserID:    id,
			TokenHash: &tokenHash,
			ExpiresAt: pgtype.Timestamptz{
				Time:  expiresAt,
				Valid: true,
			},
		},
	)
	if err != nil {
		return "", err
	}

	return uuid.UUID(resetID.Bytes).String(), nil
}

func (r *AuthRepository) GetPasswordResetByTokenHash(
	ctx context.Context,
	tokenHash string,
) (*models.PasswordReset, error) {
	row, err := r.queries.GetPasswordResetByTokenHash(ctx, &tokenHash)
	if err != nil {
		return nil, err
	}

	return &models.PasswordReset{
		ID:        uuid.UUID(row.ID.Bytes),
		UserID:    uuid.UUID(row.UserID.Bytes),
		ExpiresAt: row.ExpiresAt.Time,
		UsedAt:    nullableTime(row.UsedAt),
		CreatedAt: row.CreatedAt.Time,
	}, nil
}

func (r *AuthRepository) MarkPasswordResetUsed(
	ctx context.Context,
	resetID string,
) error {
	id, err := parseUUID(resetID)
	if err != nil {
		return err
	}

	return r.queries.MarkPasswordResetUsed(ctx, id)
}

// ResetPassword consumes the reset token, updates the password and revokes
// every refresh token for the user in one transaction.
func (r *AuthRepository) ResetPassword(
	ctx context.Context,
	resetID string,
	userID string,
	passwordHash string,
) error {
	reset, err := parseUUID(resetID)
	if err != nil {
		return err
	}

	user, err := parseUUID(userID)
	if err != nil {
		return err
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	q := r.queries.WithTx(tx)

	_, err = q.ConsumePasswordReset(ctx, reset)
	if err != nil {
		return err
	}

	if _, err := q.RevokeUnusedPasswordResetsForUser(ctx, user); err != nil {
		return err
	}

	if err := q.UpdateUserPassword(ctx, sqlc.UpdateUserPasswordParams{
		ID:           user,
		PasswordHash: passwordHash,
	}); err != nil {
		return err
	}

	if _, err := q.RevokeAllRefreshTokensForUser(ctx, user); err != nil {
		return err
	}

	return tx.Commit(ctx)
}

func (r *AuthRepository) CleanupExpired(
	ctx context.Context,
) (map[string]int64, error) {
	result := make(map[string]int64)
	var joined error

	count, err := r.queries.DeleteExpiredRefreshTokens(ctx)
	if err != nil {
		joined = errors.Join(joined, err)
	} else {
		result["refresh_tokens"] = count
	}

	count, err = r.queries.DeleteStaleEmailVerifications(ctx)
	if err != nil {
		joined = errors.Join(joined, err)
	} else {
		result["email_verifications"] = count
	}

	count, err = r.queries.DeleteOldEmailDeliveries(ctx)
	if err != nil {
		joined = errors.Join(joined, err)
	} else {
		result["email_deliveries"] = count
	}

	count, err = r.queries.DeleteExpiredPasswordResets(ctx)
	if err != nil {
		joined = errors.Join(joined, err)
	} else {
		result["password_resets"] = count
	}

	return result, joined
}

// ClaimEmailDelivery attempts to acquire an email delivery.
func (r *AuthRepository) ClaimEmailDelivery(
	ctx context.Context,
	idempotencyKey string,
	emailType string,
	recipient string,
) (string, bool, error) {
	claimToken, err := generateClaimToken()
	if err != nil {
		return "", false, err
	}

	rows, err := r.queries.ClaimEmailDelivery(
		ctx,
		sqlc.ClaimEmailDeliveryParams{
			IdempotencyKey: idempotencyKey,
			EmailType:      emailType,
			Recipient:      recipient,
			ClaimToken:     &claimToken,
		},
	)
	if err != nil {
		return "", false, err
	}

	return claimToken, rows == 1, nil
}

// MarkEmailDeliverySent marks a successfully delivered email.
func (r *AuthRepository) MarkEmailDeliverySent(
	ctx context.Context,
	idempotencyKey string,
	claimToken string,
) (bool, error) {
	rows, err := r.queries.MarkEmailDeliverySent(
		ctx,
		sqlc.MarkEmailDeliverySentParams{
			IdempotencyKey: idempotencyKey,
			ClaimToken:     &claimToken,
		},
	)
	if err != nil {
		return false, err
	}

	return rows == 1, nil
}

// ReleaseEmailDeliveryClaim makes a failed delivery available for retry.
func (r *AuthRepository) ReleaseEmailDeliveryClaim(
	ctx context.Context,
	idempotencyKey string,
	claimToken string,
	lastError string,
) (bool, error) {
	rows, err := r.queries.ReleaseEmailDeliveryClaim(
		ctx,
		sqlc.ReleaseEmailDeliveryClaimParams{
			IdempotencyKey: idempotencyKey,
			ClaimToken:     &claimToken,
			LastError:      &lastError,
		},
	)
	if err != nil {
		return false, err
	}

	return rows == 1, nil
}

func (r *AuthRepository) GetEmailDeliveryStatus(
	ctx context.Context,
	idempotencyKey string,
) (string, error) {
	return r.queries.GetEmailDeliveryStatus(ctx, idempotencyKey)
}

func generateClaimToken() (string, error) {
	token := make([]byte, 32)

	if _, err := rand.Read(token); err != nil {
		return "", err
	}

	return base64.RawURLEncoding.EncodeToString(token), nil
}

// Helpers

func parseUUID(value string) (pgtype.UUID, error) {
	var id pgtype.UUID
	err := id.Scan(value)
	return id, err
}

func mapEmailVerification(
	row sqlc.GetEmailVerificationByUserIDRow,
) *models.EmailVerification {
	return &models.EmailVerification{
		ID:          uuid.UUID(row.ID.Bytes),
		UserID:      uuid.UUID(row.UserID.Bytes),
		OTPHash:     row.OtpHash,
		TokenHash:   row.TokenHash,
		ExpiresAt:   row.ExpiresAt.Time,
		VerifiedAt:  nullableTime(row.VerifiedAt),
		Attempts:    row.Attempts,
		LockedUntil: nullableTime(row.LockedUntil),
		CreatedAt:   row.CreatedAt.Time,
	}
}

func mapCreatedUser(row sqlc.CreateUserRow) *models.User {
	return mapUser(
		row.ID,
		row.FirstName,
		row.LastName,
		row.Email,
		row.PasswordHash,
		row.PhoneNumber,
		row.Nationality,
		row.Active,
		row.Verified,
		row.CreatedAt,
		row.UpdatedAt,
	)
}

func mapUser(
	id pgtype.UUID,
	firstName string,
	lastName string,
	email string,
	passwordHash string,
	phoneNumber *string,
	nationality string,
	active *bool,
	verified *bool,
	createdAt pgtype.Timestamptz,
	updatedAt pgtype.Timestamptz,
) *models.User {
	return &models.User{
		ID:           uuid.UUID(id.Bytes),
		FirstName:    firstName,
		LastName:     lastName,
		Email:        email,
		PasswordHash: passwordHash,
		PhoneNumber:  phoneNumber,
		Nationality:  nationality,
		Active:       boolValue(active),
		Verified:     boolValue(verified),
		CreatedAt:    createdAt.Time,
		UpdatedAt:    updatedAt.Time,
	}
}

func boolValue(value *bool) bool {
	return value != nil && *value
}

func nullableTime(value pgtype.Timestamptz) *time.Time {
	if !value.Valid {
		return nil
	}

	t := value.Time
	return &t
}
