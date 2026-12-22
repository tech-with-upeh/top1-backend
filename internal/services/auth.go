package services

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"time"
	"uuid"

	"top1/internal/config"
	"top1/internal/models"
	"top1/internal/repo"
	"top1/internal/services/mail"
	"top1/internal/tasks"
	"top1/internal/utils"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
)

const (
	bcryptCost = 12

	maxVerificationAttempts = int32(5)
	verificationResendDelay = 60 * time.Second
	maxLoginFailures        = 5
	loginLockoutDuration    = 15 * time.Minute

	passwordResetTTL       = 30 * time.Minute
	passwordResetCooldown  = 60 * time.Second
	verificationCodeTTL    = 30 * time.Minute
	emailVerificationType  = "email_verification"
	passwordResetEmailType = "password_reset"
	welcomeEmailType       = "welcome"
)

type AuthService struct {
	authRepo    *repo.AuthRepository
	taskClient  *tasks.Client
	utilService *utils.UtilService
	cfg         *config.Config
	redis       *redis.Client
	dummyHash   []byte
}

func NewAuthService(
	authRepo *repo.AuthRepository,
	taskClient *tasks.Client,
	utilService *utils.UtilService,
	cfg *config.Config,
	redisClient *redis.Client,
) *AuthService {
	// Used to keep login timing roughly equal for unknown emails.
	dummyHash, _ := bcrypt.GenerateFromPassword(
		[]byte("top1-dummy-password-for-timing"),
		bcryptCost,
	)

	return &AuthService{
		authRepo:    authRepo,
		taskClient:  taskClient,
		utilService: utilService,
		cfg:         cfg,
		redis:       redisClient,
		dummyHash:   dummyHash,
	}
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func (s *AuthService) Register(
	ctx context.Context,
	user *models.User,
	password string,
) (*models.User, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	user.FirstName = strings.TrimSpace(user.FirstName)
	user.LastName = strings.TrimSpace(user.LastName)
	user.Email = normalizeEmail(user.Email)
	user.Nationality = strings.ToUpper(strings.TrimSpace(user.Nationality))
	if !models.IsValidNationality(user.Nationality) {
		return nil, ErrInvalidNationality
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	if err != nil {
		return nil, err
	}

	user.PasswordHash = string(hash)
	user.Active = false
	user.Verified = false

	otp, err := s.utilService.GenerateOTP()
	if err != nil {
		return nil, err
	}

	token, err := s.utilService.GenerateVerificationToken()
	if err != nil {
		return nil, err
	}

	otpHash, err := s.utilService.HashOTP(otp)
	if err != nil {
		return nil, err
	}

	verification := &models.EmailVerification{
		OTPHash:   otpHash,
		TokenHash: s.utilService.HashToken(token),
		ExpiresAt: time.Now().Add(verificationCodeTTL),
	}

	createdUser, err := s.authRepo.CreateWithVerification(ctx, user, verification)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrEmailAlreadyExists
		}

		if strings.Contains(err.Error(), "users_email_lower_key") ||
			strings.Contains(err.Error(), "users_email_key") {
			return nil, ErrEmailAlreadyExists
		}

		return nil, err
	}

	verificationURL := strings.TrimRight(s.cfg.AppUrl, "/") +
		"/verify-email?token=" + url.QueryEscape(token)

	body, err := mail.RenderVerificationEmail(mail.VerificationEmailData{
		FirstName:       createdUser.FirstName,
		OTP:             otp,
		VerificationURL: verificationURL,
	})
	if err != nil {
		slog.Error("Failed to render verification email", "error", err)
		return createdUser, nil
	}

	taskInfo, err := s.taskClient.SendEmail(
		ctx,
		"email-verification:"+createdUser.ID.String(),
		emailVerificationType,
		createdUser.Email,
		"Verify your Top1 account",
		body,
		true,
	)
	if err != nil {
		slog.Error("Failed to enqueue verification email",
			"email", createdUser.Email,
			"error", err,
		)
		return createdUser, nil
	}

	slog.Info("Verification email queued",
		"task_id", taskInfo.ID,
		"state", taskInfo.State,
	)

	return createdUser, nil
}

func (s *AuthService) ResendVerification(
	ctx context.Context,
	email string,
) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	email = normalizeEmail(email)

	user, err := s.authRepo.GetUserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUserNotFound
		}
		return err
	}

	if user.Verified {
		return ErrAlreadyVerified
	}

	if user.Active {
		return ErrVerificationNotAllowed
	}

	existing, err := s.authRepo.GetEmailVerificationByUserID(ctx, user.ID.String())
	if err == nil && time.Since(existing.CreatedAt) < verificationResendDelay {
		return ErrResendCooldown
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}

	otp, err := s.utilService.GenerateOTP()
	if err != nil {
		return err
	}

	token, err := s.utilService.GenerateVerificationToken()
	if err != nil {
		return err
	}

	otpHash, err := s.utilService.HashOTP(otp)
	if err != nil {
		return err
	}

	tokenHash := s.utilService.HashToken(token)
	expiresAt := time.Now().Add(verificationCodeTTL)

	if err := s.authRepo.UpdateEmailVerification(
		ctx,
		user.ID.String(),
		otpHash,
		tokenHash,
		expiresAt,
	); err != nil {
		return err
	}

	verificationURL := strings.TrimRight(s.cfg.AppUrl, "/") +
		"/verify-email?token=" + url.QueryEscape(token)

	body, err := mail.RenderVerificationEmail(mail.VerificationEmailData{
		FirstName:       user.FirstName,
		OTP:             otp,
		VerificationURL: verificationURL,
	})
	if err != nil {
		return err
	}

	taskInfo, err := s.taskClient.SendEmail(
		ctx,
		"resend-verification:"+uuid.New().String(),
		emailVerificationType,
		user.Email,
		"Verify your Top1 account",
		body,
		true,
	)
	if err != nil {
		slog.Error("Failed to enqueue verification email",
			"email", user.Email,
			"error", err,
		)
		return err
	}

	slog.Info("Verification email queued",
		"task_id", taskInfo.ID,
		"state", taskInfo.State,
	)

	return nil
}

func (s *AuthService) VerifyOTP(
	ctx context.Context,
	email string,
	code string,
) (*models.LoggedInResponse, error) {
	return s.verifyEmailCredential(ctx, email, code, true)
}

func (s *AuthService) VerifyToken(
	ctx context.Context,
	email string,
	token string,
) (*models.LoggedInResponse, error) {
	return s.verifyEmailCredential(ctx, email, token, false)
}

func (s *AuthService) verifyEmailCredential(
	ctx context.Context,
	email string,
	credential string,
	isOTP bool,
) (*models.LoggedInResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	email = normalizeEmail(email)
	credential = strings.TrimSpace(credential)

	user, err := s.authRepo.GetUserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrInvalidOTP
		}
		return nil, err
	}

	if user.Verified {
		return nil, ErrAlreadyVerified
	}

	verification, err := s.authRepo.GetEmailVerificationByUserID(
		ctx,
		user.ID.String(),
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrInvalidOTP
		}
		return nil, err
	}

	now := time.Now()

	if verification.VerifiedAt != nil {
		return nil, ErrAlreadyVerified
	}

	if verification.LockedUntil != nil && now.Before(*verification.LockedUntil) {
		return nil, ErrTooManyAttempts
	}

	if now.After(verification.ExpiresAt) {
		return nil, ErrInvalidOTP
	}

	var valid bool

	if isOTP {
		valid, err = s.utilService.VerifyOTP(credential, verification.OTPHash)
		if err != nil {
			return nil, ErrSystemFault
		}
	} else {
		valid = s.utilService.VerifyToken(credential, verification.TokenHash)
	}

	if !valid {
		attempts, lockedUntil, incErr := s.authRepo.IncrementVerificationAttempts(
			ctx,
			user.ID.String(),
			maxVerificationAttempts,
		)
		if incErr != nil {
			return nil, incErr
		}

		if (lockedUntil != nil && now.Before(*lockedUntil)) ||
			attempts >= maxVerificationAttempts {
			slog.Warn("auth.otp.locked",
				"user_id", user.ID.String(),
				"attempts", attempts,
			)
			return nil, ErrTooManyAttempts
		}

		return nil, ErrInvalidOTP
	}

	if err := s.authRepo.MarkEmailVerified(ctx, user.ID.String()); err != nil {
		if errors.Is(err, repo.ErrInvalidOrExpiredCode) {
			return nil, ErrInvalidOTP
		}
		return nil, err
	}

	slog.Info("auth.email.verified", "user_id", user.ID.String())

	resp, err := s.issueTokens(ctx, user.ID.String(), false)
	if err != nil {
		return nil, err
	}

	s.sendWelcomeEmail(ctx, user)

	return resp, nil
}

func (s *AuthService) Login(
	ctx context.Context,
	email string,
	password string,
	rememberMe bool,
) (*models.LoggedInResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	email = normalizeEmail(email)

	if s.isLoginLocked(ctx, email) {
		return nil, ErrAccountLocked
	}

	user, err := s.authRepo.GetUserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// Keep timing similar to an existing account.
			_ = bcrypt.CompareHashAndPassword(s.dummyHash, []byte(password))
			s.recordLoginFailure(ctx, email)
			slog.Warn("auth.login.failed", "email", email, "reason", "unknown_user")
			return nil, ErrInvalidCredentials
		}

		return nil, err
	}

	if err := bcrypt.CompareHashAndPassword(
		[]byte(user.PasswordHash),
		[]byte(password),
	); err != nil {
		s.recordLoginFailure(ctx, email)
		slog.Warn("auth.login.failed", "user_id", user.ID.String(), "reason", "bad_password")
		return nil, ErrInvalidCredentials
	}

	if !user.Verified {
		return nil, ErrEmailNotVerified
	}

	if !user.Active {
		return nil, ErrAccountDisabled
	}

	s.resetLoginFailures(ctx, email)
	slog.Info("auth.login.success", "user_id", user.ID.String())

	resp, err := s.issueTokens(ctx, user.ID.String(), rememberMe)
	if err != nil {
		return nil, err
	}

	return resp, nil
}

func (s *AuthService) Refresh(
	ctx context.Context,
	refreshToken string,
) (*models.LoggedInResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	claims, err := s.utilService.ValidateRefreshToken(refreshToken)
	if err != nil {
		return nil, ErrInvalidRefreshToken
	}

	user, err := s.authRepo.GetUserByID(ctx, claims.UserID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrInvalidRefreshToken
		}
		return nil, err
	}

	if !user.Active || !user.Verified {
		_, _ = s.authRepo.RevokeAllRefreshTokensForUser(ctx, user.ID.String())
		return nil, ErrInvalidRefreshToken
	}

	oldTokenHash := s.utilService.HashToken(refreshToken)

	state, err := s.authRepo.GetRefreshTokenByHash(
		ctx,
		user.ID.String(),
		oldTokenHash,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrInvalidRefreshToken
		}
		return nil, err
	}

	if state.RevokedAt != nil {
		// A revoked token was replayed: assume theft and kill the session family.
		if _, revokeErr := s.authRepo.RevokeRefreshTokenFamily(
			ctx,
			state.FamilyID.String(),
		); revokeErr != nil {
			slog.Error("auth.refresh.revoke_family_failed", "error", revokeErr)
		}

		slog.Warn("auth.refresh.reuse_detected",
			"user_id", user.ID.String(),
			"family_id", state.FamilyID.String(),
		)
		return nil, ErrInvalidRefreshToken
	}

	if time.Now().After(state.ExpiresAt) {
		return nil, ErrInvalidRefreshToken
	}

	accessDuration := s.accessTokenTTL()
	refreshDuration := s.refreshTokenTTL(claims.RememberMe)

	accessToken, accessExpiresAt, err := s.utilService.GenerateAccessTokenWithExpiry(
		claims.UserID,
		accessDuration,
	)
	if err != nil {
		return nil, err
	}

	newRefreshToken, refreshExpiresAt, err := s.utilService.GenerateRefreshTokenWithExpiry(
		claims.UserID,
		refreshDuration,
		claims.RememberMe,
	)
	if err != nil {
		return nil, err
	}

	err = s.authRepo.RotateRefreshToken(
		ctx,
		claims.UserID,
		oldTokenHash,
		s.utilService.HashToken(newRefreshToken),
		state.FamilyID.String(),
		refreshExpiresAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrInvalidRefreshToken
		}
		return nil, err
	}

	return newLoggedInResponse(
		accessToken,
		newRefreshToken,
		accessExpiresAt,
		refreshExpiresAt,
		accessDuration,
		refreshDuration,
	), nil
}

func (s *AuthService) Logout(
	ctx context.Context,
	refreshToken string,
) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	claims, err := s.utilService.ValidateRefreshToken(refreshToken)
	if err != nil {
		return ErrInvalidRefreshToken
	}

	tokenHash := s.utilService.HashToken(refreshToken)

	err = s.authRepo.RevokeRefreshToken(
		ctx,
		claims.UserID,
		tokenHash,
	)
	if err != nil {
		if errors.Is(err, repo.ErrRefreshTokenNotFound) {
			return ErrInvalidRefreshToken
		}
		return err
	}

	return nil
}

func (s *AuthService) ForgotPassword(
	ctx context.Context,
	email string,
) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	email = normalizeEmail(email)

	if !s.allowPasswordResetRequest(ctx, email) {
		return nil
	}

	user, err := s.authRepo.GetUserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}

	if !user.Active || !user.Verified {
		return nil
	}

	token, err := s.utilService.GenerateVerificationToken()
	if err != nil {
		return err
	}

	tokenHash := s.utilService.HashToken(token)
	expiresAt := time.Now().Add(passwordResetTTL)

	resetID, err := s.authRepo.CreatePasswordReset(
		ctx,
		user.ID.String(),
		tokenHash,
		expiresAt,
	)
	if err != nil {
		return err
	}

	resetURL := strings.TrimRight(s.cfg.AppUrl, "/") +
		"/reset-password?token=" + url.QueryEscape(token)

	body, err := mail.RenderPasswordResetEmail(mail.PasswordResetEmailData{
		FirstName: user.FirstName,
		ResetURL:  resetURL,
	})
	if err != nil {
		return err
	}

	_, err = s.taskClient.SendEmail(
		ctx,
		"password-reset:"+resetID,
		passwordResetEmailType,
		user.Email,
		"Reset your Top1 password",
		body,
		true,
	)
	if err != nil {
		slog.Error("Failed to enqueue password reset email",
			"email", user.Email,
			"error", err,
		)
		return nil
	}

	slog.Info("auth.password_reset.requested", "user_id", user.ID.String())

	return nil
}

func (s *AuthService) ResetPassword(
	ctx context.Context,
	token string,
	password string,
) (*models.LoggedInResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	token = strings.TrimSpace(token)
	if token == "" {
		return nil, ErrInvalidResetToken
	}

	tokenHash := s.utilService.HashToken(token)

	reset, err := s.authRepo.GetPasswordResetByTokenHash(ctx, tokenHash)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrInvalidResetToken
		}
		return nil, err
	}

	if reset.UsedAt != nil || time.Now().After(reset.ExpiresAt) {
		return nil, ErrInvalidResetToken
	}

	user, err := s.authRepo.GetUserByID(ctx, reset.UserID.String())
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrInvalidResetToken
		}
		return nil, err
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	if err != nil {
		return nil, err
	}

	if err := s.authRepo.ResetPassword(
		ctx,
		reset.ID.String(),
		user.ID.String(),
		string(hash),
	); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrInvalidResetToken
		}
		return nil, err
	}

	slog.Info("auth.password_reset.completed", "user_id", user.ID.String())

	response, err := s.issueTokens(ctx, user.ID.String(), false)
	if err != nil {
		return nil, err
	}
	return response, nil
}

func (s *AuthService) sendWelcomeEmail(
	ctx context.Context,
	user *models.User,
) {
	if user == nil {
		return
	}

	claimed, err := s.authRepo.ClaimWelcomeEmail(ctx, user.ID.String())
	if err != nil {
		slog.Error("auth.welcome_email.claim_failed",
			"user_id", user.ID.String(),
			"error", err,
		)
		return
	}

	if !claimed {
		return
	}

	baseURL := strings.TrimRight(s.cfg.AppUrl, "/")

	body, err := mail.RenderWelcomeEmail(mail.WelcomeEmailData{
		FirstName:   user.FirstName,
		IdentityURL: baseURL + "/verify-identity",
		CreatorURL:  baseURL + "/creator/onboarding",
		BusinessURL: baseURL + "/business/onboarding",
	})
	if err != nil {
		s.releaseWelcomeEmail(ctx, user.ID.String())
		slog.Error("auth.welcome_email.render_failed",
			"user_id", user.ID.String(),
			"error", err,
		)
		return
	}

	_, err = s.taskClient.SendEmail(
		ctx,
		"welcome:"+user.ID.String()+":"+uuid.New().String(),
		welcomeEmailType,
		user.Email,
		"Welcome to Top1 - verify your identity and create your profile",
		body,
		true,
	)
	if err != nil {
		s.releaseWelcomeEmail(ctx, user.ID.String())
		slog.Error("auth.welcome_email.enqueue_failed",
			"user_id", user.ID.String(),
			"error", err,
		)
		return
	}

	slog.Info("auth.welcome_email.queued", "user_id", user.ID.String())
}

func (s *AuthService) releaseWelcomeEmail(
	ctx context.Context,
	userID string,
) {
	if err := s.authRepo.ReleaseWelcomeEmail(ctx, userID); err != nil {
		slog.Error("auth.welcome_email.release_failed",
			"user_id", userID,
			"error", err,
		)
	}
}

func (s *AuthService) issueTokens(
	ctx context.Context,
	userID string,
	rememberMe bool,
) (*models.LoggedInResponse, error) {
	accessDuration := s.accessTokenTTL()
	refreshDuration := s.refreshTokenTTL(rememberMe)

	accessToken, accessExpiresAt, err := s.utilService.GenerateAccessTokenWithExpiry(
		userID,
		accessDuration,
	)
	if err != nil {
		return nil, err
	}

	refreshToken, refreshExpiresAt, err := s.utilService.GenerateRefreshTokenWithExpiry(
		userID,
		refreshDuration,
		rememberMe,
	)
	if err != nil {
		return nil, err
	}

	if err := s.authRepo.CreateRefreshToken(
		ctx,
		userID,
		s.utilService.HashToken(refreshToken),
		uuid.New().String(),
		refreshExpiresAt,
	); err != nil {
		return nil, err
	}

	return newLoggedInResponse(
		accessToken,
		refreshToken,
		accessExpiresAt,
		refreshExpiresAt,
		accessDuration,
		refreshDuration,
	), nil
}

func (s *AuthService) accessTokenTTL() time.Duration {
	if s.cfg != nil && s.cfg.AccessTokenTTLMinutes > 0 {
		return time.Duration(s.cfg.AccessTokenTTLMinutes) * time.Minute
	}
	return utils.AccessTokenDuration
}

func (s *AuthService) refreshTokenTTL(rememberMe bool) time.Duration {
	if rememberMe {
		if s.cfg != nil && s.cfg.RememberMeTTLDays > 0 {
			return time.Duration(s.cfg.RememberMeTTLDays) * 24 * time.Hour
		}
		return utils.RememberMeDuration
	}
	if s.cfg != nil && s.cfg.RefreshTokenTTLHours > 0 {
		return time.Duration(s.cfg.RefreshTokenTTLHours) * time.Hour
	}
	return utils.RefreshTokenDuration
}

func newLoggedInResponse(
	accessToken string,
	refreshToken string,
	accessExpiresAt time.Time,
	refreshExpiresAt time.Time,
	accessDuration time.Duration,
	refreshDuration time.Duration,
) *models.LoggedInResponse {
	return &models.LoggedInResponse{
		AccessToken:      accessToken,
		RefreshToken:     refreshToken,
		TokenType:        "Bearer",
		ExpiresIn:        int64(accessDuration / time.Second),
		ExpiresAt:        accessExpiresAt,
		RefreshExpiresIn: int64(refreshDuration / time.Second),
		RefreshExpiresAt: refreshExpiresAt,
	}
}

func (s *AuthService) isLoginLocked(ctx context.Context, email string) bool {
	if s.redis == nil {
		return false
	}

	count, err := s.redis.Get(ctx, s.loginFailureKey(email)).Int()
	if err != nil {
		return false
	}

	return count >= maxLoginFailures
}

func (s *AuthService) recordLoginFailure(ctx context.Context, email string) {
	if s.redis == nil {
		return
	}

	key := s.loginFailureKey(email)

	pipe := s.redis.TxPipeline()
	pipe.Incr(ctx, key)
	pipe.Expire(ctx, key, loginLockoutDuration)
	if _, err := pipe.Exec(ctx); err != nil {
		slog.Error("auth.login.lockout_failed", "error", err)
	}
}

func (s *AuthService) resetLoginFailures(ctx context.Context, email string) {
	if s.redis == nil {
		return
	}

	if err := s.redis.Del(ctx, s.loginFailureKey(email)).Err(); err != nil {
		slog.Error("auth.login.lockout_reset_failed", "error", err)
	}
}

func (s *AuthService) loginFailureKey(email string) string {
	return "auth:login:fail:" + email
}

func (s *AuthService) allowPasswordResetRequest(
	ctx context.Context,
	email string,
) bool {
	if s.redis == nil {
		return true
	}

	ok, err := s.redis.SetNX(
		ctx,
		"auth:password-reset:cooldown:"+email,
		"1",
		passwordResetCooldown,
	).Result()
	if err != nil {
		slog.Error("auth.password_reset.cooldown_failed", "error", err)
		return true
	}

	return ok
}
