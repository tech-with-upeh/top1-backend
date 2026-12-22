package services

import (
	"testing"
	"time"
)

func TestNormalizeEmail(t *testing.T) {
	cases := map[string]string{
		"  User@Example.COM ": "user@example.com",
		"already@lower.com":   "already@lower.com",
		"":                    "",
	}

	for input, want := range cases {
		if got := normalizeEmail(input); got != want {
			t.Errorf("normalizeEmail(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestNewLoggedInResponseIncludesTokenMetadata(t *testing.T) {
	now := time.Date(2026, 12, 18, 17, 0, 0, 0, time.UTC)
	accessExpiry := now.Add(time.Hour)
	refreshExpiry := now.Add(24 * time.Hour)
	response := newLoggedInResponse(
		"access-token",
		"refresh-token",
		accessExpiry,
		refreshExpiry,
		time.Hour,
		24*time.Hour,
	)
	if response.AccessToken != "access-token" ||
		response.RefreshToken != "refresh-token" ||
		response.TokenType != "Bearer" ||
		response.ExpiresIn != 3600 ||
		!response.ExpiresAt.Equal(accessExpiry) ||
		response.RefreshExpiresIn != 86400 ||
		!response.RefreshExpiresAt.Equal(refreshExpiry) {
		t.Fatalf("token response = %+v", response)
	}
}
