package repo

import "errors"

var (
	ErrInvalidCredentials   = errors.New("invalid email or password")
	ErrEmailNotVerified     = errors.New("email not verified")
	ErrAccountDisabled      = errors.New("account is disabled")
	ErrRefreshTokenNotFound = errors.New("refresh token not found")

	ErrCreatorProfileExists   = errors.New("creator profile already exists")
	ErrCreatorProfileNotFound = errors.New("creator profile not found")

	ErrBusinessProfileNotFound = errors.New("business profile not found")
)
