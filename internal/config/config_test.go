package config

import (
	"os"
	"strings"
	"testing"
)

const (
	testJWT = "0123456789abcdef0123456789abcdef"
	testOTP = "abcdef0123456789abcdef0123456789"
)

var rateLimitEnvKeys = []string{
	"RATE_LIMIT_GLOBAL_PER_MINUTE",
	"RATE_LIMIT_ONBOARDING_PER_HOUR",
	"RATE_LIMIT_LOGIN_PER_MINUTE",
	"RATE_LIMIT_REGISTER_PER_HOUR",
	"RATE_LIMIT_RESEND_PER_HOUR",
	"RATE_LIMIT_VERIFY_PER_10_MINUTES",
	"RATE_LIMIT_FORGOT_PER_HOUR",
	"RATE_LIMIT_RESET_PER_HOUR",
	"RATE_LIMIT_REFRESH_PER_MINUTE",
	"RATE_LIMIT_LOGOUT_PER_MINUTE",
}

func setRequiredEnv(t *testing.T) {
	t.Helper()

	t.Setenv("APP_ENV", "development")
	t.Setenv("JWT_SECRET", testJWT)
	t.Setenv("OTP_SECRET", testOTP)
	t.Setenv("DATABASE_URL", "postgres://top1:top1@localhost:5432/top1")
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")

	for _, key := range rateLimitEnvKeys {
		t.Setenv(key, "")
	}
}

func unsetEnv(t *testing.T, key string) {
	t.Helper()

	value, present := os.LookupEnv(key)
	if err := os.Unsetenv(key); err != nil {
		t.Fatalf("unset %s: %v", key, err)
	}

	t.Cleanup(func() {
		if present {
			_ = os.Setenv(key, value)
		} else {
			_ = os.Unsetenv(key)
		}
	})
}

func TestLoadValidConfig(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.JWTSecret != testJWT {
		t.Fatal("jwt secret not loaded")
	}
	if cfg.OTPSecret != testOTP {
		t.Fatal("otp secret not loaded")
	}
	if cfg.Env != "development" {
		t.Fatalf("env = %q", cfg.Env)
	}
	if cfg.Port != "8000" {
		t.Fatalf("port = %q", cfg.Port)
	}
	if len(cfg.CORSAllowedOrigins) != 1 ||
		cfg.CORSAllowedOrigins[0] != "http://localhost:3000" {
		t.Fatalf("cors defaults = %#v", cfg.CORSAllowedOrigins)
	}
	if cfg.MaxBodyBytes != 2<<20 {
		t.Fatalf("max body = %d", cfg.MaxBodyBytes)
	}
	if !cfg.EnableSwagger {
		t.Fatal("swagger should be enabled in development by default")
	}

	assertDevelopmentRateLimits(t, cfg.RateLimits)
}

func assertDevelopmentRateLimits(t *testing.T, limits RateLimits) {
	t.Helper()

	want := RateLimits{
		GlobalPerMinute:     300,
		OnboardingPerHour:   100,
		VerificationPerHour: 20,
		LoginPerMinute:      60,
		RegisterPerHour:     20,
		ResendPerHour:       20,
		VerifyPer10Minutes:  100,
		ForgotPerHour:       20,
		ResetPerHour:        30,
		RefreshPerMinute:    120,
		LogoutPerMinute:     120,
	}

	if limits != want {
		t.Fatalf("development rate limits = %#v, want %#v", limits, want)
	}
}

func TestPayoutReferenceSuffixConfig(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("PAYOUT_REFERENCE_SUFFIX", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load default payout suffix: %v", err)
	}
	if cfg.PayoutReferenceSuffix != "" {
		t.Fatalf("default payout suffix = %q, want empty", cfg.PayoutReferenceSuffix)
	}

	t.Setenv("PAYOUT_REFERENCE_SUFFIX", " _PMCKDU_1 ")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load test payout suffix: %v", err)
	}
	if cfg.PayoutReferenceSuffix != "_PMCKDU_1" {
		t.Fatalf("payout suffix = %q", cfg.PayoutReferenceSuffix)
	}

	t.Setenv("PAYOUT_REFERENCE_SUFFIX", "_bad suffix!")
	if _, err := Load(); err == nil {
		t.Fatal("expected invalid PAYOUT_REFERENCE_SUFFIX to fail")
	}
}

func TestTokenTTLDefaultsAndOverrides(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("ACCESS_TOKEN_TTL_MINUTES", "")
	t.Setenv("REFRESH_TOKEN_TTL_HOURS", "")
	t.Setenv("REMEMBER_ME_TTL_DAYS", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load default TTLs: %v", err)
	}
	if cfg.AccessTokenTTLMinutes != 60 ||
		cfg.RefreshTokenTTLHours != 24 ||
		cfg.RememberMeTTLDays != 30 {
		t.Fatalf("default TTLs = %d/%d/%d, want 60/24/30",
			cfg.AccessTokenTTLMinutes, cfg.RefreshTokenTTLHours, cfg.RememberMeTTLDays)
	}

	t.Setenv("ACCESS_TOKEN_TTL_MINUTES", "120")
	t.Setenv("REFRESH_TOKEN_TTL_HOURS", "48")
	t.Setenv("REMEMBER_ME_TTL_DAYS", "7")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load override TTLs: %v", err)
	}
	if cfg.AccessTokenTTLMinutes != 120 ||
		cfg.RefreshTokenTTLHours != 48 ||
		cfg.RememberMeTTLDays != 7 {
		t.Fatalf("override TTLs = %d/%d/%d, want 120/48/7",
			cfg.AccessTokenTTLMinutes, cfg.RefreshTokenTTLHours, cfg.RememberMeTTLDays)
	}

	t.Setenv("ACCESS_TOKEN_TTL_MINUTES", "0")
	if _, err := Load(); err == nil {
		t.Fatal("expected invalid ACCESS_TOKEN_TTL_MINUTES to fail")
	}
}

func TestFlutterwaveRedirectURLDefaultAndOverride(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("APP_URL", "https://app.top1.test/")
	unsetEnv(t, "FLUTTERWAVE_REDIRECT_URL")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load default redirect: %v", err)
	}
	if cfg.FlutterwaveRedirectURL != "https://app.top1.test/wallet/topup/complete" {
		t.Fatalf("default redirect = %q", cfg.FlutterwaveRedirectURL)
	}

	t.Setenv("FLUTTERWAVE_REDIRECT_URL", "  https://pay.top1.test/return  ")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load override redirect: %v", err)
	}
	if cfg.FlutterwaveRedirectURL != "https://pay.top1.test/return" {
		t.Fatalf("override redirect = %q", cfg.FlutterwaveRedirectURL)
	}
}

func TestLoadRejectsShortJWTSecret(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("JWT_SECRET", "too-short")

	if _, err := Load(); err == nil {
		t.Fatal("expected an error for a short JWT secret")
	}
}

func TestLoadRejectsMissingOTPSecret(t *testing.T) {
	setRequiredEnv(t)
	unsetEnv(t, "OTP_SECRET")

	if _, err := Load(); err == nil {
		t.Fatal("expected an error for a missing OTP secret")
	}
}

func TestLoadLegacyEnvFallback(t *testing.T) {
	setRequiredEnv(t)
	unsetEnv(t, "JWT_SECRET")
	t.Setenv("JWTSecret", testJWT)
	t.Setenv("AppUrl", "http://legacy.local")
	unsetEnv(t, "APP_URL")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.JWTSecret != testJWT {
		t.Fatal("legacy JWTSecret fallback failed")
	}
	if cfg.AppUrl != "http://legacy.local" {
		t.Fatalf("legacy AppUrl fallback = %q", cfg.AppUrl)
	}
}

func TestProductionDefaults(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("APP_ENV", "production")
	unsetEnv(t, "ENABLE_SWAGGER")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if !cfg.IsProduction() {
		t.Fatal("expected production mode")
	}
	if cfg.EnableSwagger {
		t.Fatal("swagger must default to disabled in production")
	}

	want := RateLimits{
		GlobalPerMinute:     120,
		OnboardingPerHour:   20,
		VerificationPerHour: 5,
		LoginPerMinute:      10,
		RegisterPerHour:     5,
		ResendPerHour:       5,
		VerifyPer10Minutes:  20,
		ForgotPerHour:       5,
		ResetPerHour:        10,
		RefreshPerMinute:    30,
		LogoutPerMinute:     30,
	}
	if cfg.RateLimits != want {
		t.Fatalf("production rate limits = %#v, want %#v", cfg.RateLimits, want)
	}
}

func TestTrustedProxiesAndCORSListParsing(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("TRUSTED_PROXIES", "10.0.0.0/8, 192.168.1.0/24")
	t.Setenv("CORS_ALLOWED_ORIGINS", "https://a.example, https://b.example")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if strings.Join(cfg.TrustedProxies, ",") != "10.0.0.0/8,192.168.1.0/24" {
		t.Fatalf("trusted proxies = %#v", cfg.TrustedProxies)
	}
	if len(cfg.CORSAllowedOrigins) != 2 {
		t.Fatalf("cors origins = %#v", cfg.CORSAllowedOrigins)
	}
}

func TestRateLimitEnvOverrides(t *testing.T) {
	setRequiredEnv(t)

	t.Setenv("RATE_LIMIT_GLOBAL_PER_MINUTE", "500")
	t.Setenv("RATE_LIMIT_ONBOARDING_PER_HOUR", "50")
	t.Setenv("RATE_LIMIT_VERIFICATION_PER_HOUR", "10")
	t.Setenv("RATE_LIMIT_LOGIN_PER_MINUTE", "40")
	t.Setenv("RATE_LIMIT_REGISTER_PER_HOUR", "30")
	t.Setenv("RATE_LIMIT_RESEND_PER_HOUR", "25")
	t.Setenv("RATE_LIMIT_VERIFY_PER_10_MINUTES", "60")
	t.Setenv("RATE_LIMIT_FORGOT_PER_HOUR", "15")
	t.Setenv("RATE_LIMIT_RESET_PER_HOUR", "12")
	t.Setenv("RATE_LIMIT_REFRESH_PER_MINUTE", "80")
	t.Setenv("RATE_LIMIT_LOGOUT_PER_MINUTE", "70")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	want := RateLimits{
		GlobalPerMinute:     500,
		OnboardingPerHour:   50,
		VerificationPerHour: 10,
		LoginPerMinute:      40,
		RegisterPerHour:     30,
		ResendPerHour:       25,
		VerifyPer10Minutes:  60,
		ForgotPerHour:       15,
		ResetPerHour:        12,
		RefreshPerMinute:    80,
		LogoutPerMinute:     70,
	}
	if cfg.RateLimits != want {
		t.Fatalf("overridden rate limits = %#v, want %#v", cfg.RateLimits, want)
	}
}

func TestFlutterwaveConfig(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("FLUTTERWAVE_BASE_URL", "https://api.flutterwave.test/v3/")
	t.Setenv("FLUTTERWAVE_PUBLIC_KEY", "FLWPUBK_TEST-public")
	t.Setenv("FLUTTERWAVE_SECRET_KEY", "FLWSECK_TEST-secret")
	t.Setenv("FLUTTERWAVE_ENCRYPTION_KEY", "enc-key")
	t.Setenv("FLUTTERWAVE_WEBHOOK_HASH", "webhook-hash")
	t.Setenv("PAYMENTS_ENCRYPTION_KEY", "payments-key")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.FlutterwaveBaseURL != "https://api.flutterwave.test/v3" {
		t.Fatalf("FlutterwaveBaseURL = %q", cfg.FlutterwaveBaseURL)
	}
	if cfg.FlutterwavePublicKey != "FLWPUBK_TEST-public" ||
		cfg.FlutterwaveSecretKey != "FLWSECK_TEST-secret" ||
		cfg.FlutterwaveEncryptionKey != "enc-key" ||
		cfg.FlutterwaveWebhookHash != "webhook-hash" ||
		cfg.PaymentsEncryptionKey != "payments-key" {
		t.Fatal("Flutterwave/payment config values were not loaded")
	}
	if !cfg.FlutterwaveEnabled() {
		t.Fatal("FlutterwaveEnabled() should be true with a secret key")
	}
	if !cfg.FlutterwaveWebhookEnabled() {
		t.Fatal("FlutterwaveWebhookEnabled() should be true with a webhook hash")
	}
}

func TestFlutterwaveConfigDefaultsWhenMissing(t *testing.T) {
	setRequiredEnv(t)
	for _, key := range []string{
		"FLUTTERWAVE_BASE_URL",
		"FLUTTERWAVE_PUBLIC_KEY",
		"FLUTTERWAVE_SECRET_KEY",
		"FLUTTERWAVE_ENCRYPTION_KEY",
		"FLUTTERWAVE_WEBHOOK_HASH",
		"PAYMENTS_ENCRYPTION_KEY",
	} {
		t.Setenv(key, "")
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.FlutterwaveBaseURL != DefaultFlutterwaveBaseURL {
		t.Fatalf("default FlutterwaveBaseURL = %q", cfg.FlutterwaveBaseURL)
	}
	if cfg.FlutterwaveEnabled() {
		t.Fatal("FlutterwaveEnabled() should be false without a secret key")
	}
	if cfg.FlutterwaveWebhookEnabled() {
		t.Fatal("FlutterwaveWebhookEnabled() should be false without a webhook hash")
	}
}

func TestPayoutConfigFlags(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("PAYOUTS_ENABLED", "true")
	t.Setenv("PAYOUT_CORRIDORS", " NGN_BANK , USD_BANK ,, ")
	t.Setenv("PAYOUT_STABLECOIN_ENABLED", "true")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if !cfg.PayoutsEnabled {
		t.Fatal("PayoutsEnabled should be true")
	}
	if !cfg.StablecoinPayoutsEnabled {
		t.Fatal("StablecoinPayoutsEnabled should be true")
	}
	if len(cfg.PayoutCorridors) != 2 ||
		cfg.PayoutCorridors[0] != "NGN_BANK" ||
		cfg.PayoutCorridors[1] != "USD_BANK" {
		t.Fatalf("PayoutCorridors = %#v", cfg.PayoutCorridors)
	}
}

func TestPayoutConfigDefaultsOff(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("PAYOUTS_ENABLED", "")
	t.Setenv("PAYOUT_CORRIDORS", "")
	t.Setenv("PAYOUT_STABLECOIN_ENABLED", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.PayoutsEnabled || cfg.StablecoinPayoutsEnabled {
		t.Fatalf("payout flags must default off: payouts=%v stablecoin=%v",
			cfg.PayoutsEnabled, cfg.StablecoinPayoutsEnabled)
	}
	if len(cfg.PayoutCorridors) != 0 {
		t.Fatalf("PayoutCorridors = %#v, want empty", cfg.PayoutCorridors)
	}
}

func TestInvalidPayoutFlag(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("PAYOUTS_ENABLED", "maybe")

	if _, err := Load(); err == nil {
		t.Fatal("expected an error for a non-boolean payout flag")
	}
}

func TestInvalidRateLimitEnv(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("RATE_LIMIT_ONBOARDING_PER_HOUR", "0")

	if _, err := Load(); err == nil {
		t.Fatal("expected an error for a non-positive rate limit")
	}
}
