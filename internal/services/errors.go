package services

import "errors"

var ErrEmailAlreadyExists = errors.New("email already exists")
var (
	ErrUserNotFound    = errors.New("user not found")
	ErrAlreadyVerified = errors.New("email already verified")
	ErrInvalidOTP      = errors.New("invalid or expired OTP")
	ErrSystemFault     = errors.New("Internal System Error Occured")
)

var (
	ErrInvalidCredentials     = errors.New("invalid email or password")
	ErrInvalidNationality     = errors.New("nationality must be a two-letter ISO country code")
	ErrEmailNotVerified       = errors.New("email not verified")
	ErrAccountDisabled        = errors.New("account is disabled")
	ErrInvalidRefreshToken    = errors.New("invalid refresh token")
	ErrVerificationNotAllowed = errors.New("account verification not allowed")
	ErrTooManyAttempts        = errors.New("too many verification attempts; request a new code")
	ErrAccountLocked          = errors.New("too many failed login attempts; try again later")
	ErrResendCooldown         = errors.New("verification email was sent recently; try again shortly")
	ErrInvalidResetToken      = errors.New("invalid or expired password reset token")
)
