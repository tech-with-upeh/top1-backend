package config

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

const (
	// DefaultDiditWorkflowID is the "Basic KYC" workflow
	// (OCR + LIVENESS + FACE_MATCH + IP_ANALYSIS). It is per-session config,
	// not a secret, so it lives in code rather than the environment.
	DefaultDiditWorkflowID = "bafaaaf9-a41a-4fdf-9756-560fe10f7e2f"
	// DefaultDiditKYBWorkflowID is the "Top1 Basic KYB" workflow
	// (KYB_REGISTRY only, Lite/basic tier, 250 countries at $2.00/session).
	DefaultDiditKYBWorkflowID = "d4c8be6c-698a-4c6d-9cd8-c3abb52aa30e"
	DefaultDiditBaseURL       = "https://verification.didit.me"

	// SocialLens is the public social metrics provider used by the creator
	// review pipeline. Base URL is not secret; the API key is.
	DefaultSocialLensBaseURL = "https://api.sociallens.dev"
	// DefaultCreatorAutoApproveMinScore is the minimum 0-100 score a creator
	// needs for the 6-hour auto-decision fallback to approve instead of reject.
	DefaultCreatorAutoApproveMinScore = 50
	// DefaultCreatorReviewAutoDecideMinutes is the human review window (6 hours)
	// that starts once enrichment finishes.
	DefaultCreatorReviewAutoDecideMinutes = 360

	// DefaultFlutterwaveBaseURL is Flutterwave's v3 API base. Test vs live is
	// selected by the prefix of the API keys, not by a different host.
	DefaultFlutterwaveBaseURL = "https://api.flutterwave.com/v3"

	DefaultAccessTokenTTLMinutes = 60
	DefaultRefreshTokenTTLHours  = 24
	DefaultRememberMeTTLDays     = 30
)

type RateLimits struct {
	GlobalPerMinute     int
	OnboardingPerHour   int
	VerificationPerHour int
	LoginPerMinute      int
	RegisterPerHour     int
	ResendPerHour       int
	VerifyPer10Minutes  int
	ForgotPerHour       int
	ResetPerHour        int
	RefreshPerMinute    int
	LogoutPerMinute     int
}

type Config struct {
	Env  string
	Port string

	DbUrl    string
	RedisUrl string

	SMTPHost string
	SMTPPort int
	SMTPUser string
	SMTPPass string
	SMTPTLS  bool
	MailFrom string

	JWTSecret             string
	OTPSecret             string
	AppUrl                string
	AccessTokenTTLMinutes int
	RefreshTokenTTLHours  int
	RememberMeTTLDays     int

	DiditAPIKey        string
	DiditWebhookSecret string
	DiditWorkflowID    string
	DiditKYBWorkflowID string
	DiditBaseURL       string

	SocialLensAPIKey               string
	SocialLensBaseURL              string
	SocialLensDNSServer            string
	AdminUserIDs                   []string
	CreatorAutoApproveMinScore     int
	CreatorReviewAutoDecideMinutes int

	FlutterwaveBaseURL       string
	FlutterwavePublicKey     string
	FlutterwaveSecretKey     string
	FlutterwaveEncryptionKey string
	FlutterwaveWebhookHash   string
	FlutterwaveRedirectURL   string
	FlutterwaveMerchantID    string
	PaymentsEncryptionKey    string

	PayoutsEnabled           bool
	PayoutCorridors          []string
	PayoutReferenceSuffix    string
	StablecoinPayoutsEnabled bool
	StablecoinFundingEnabled bool

	TrustedProxies     []string
	CORSAllowedOrigins []string
	EnableSwagger      bool
	MaxBodyBytes       int64

	RateLimits RateLimits
}

// DiditEnabled reports whether the API key needed to create KYC sessions is
// configured. Missing credentials degrade the verification routes to 503
// instead of preventing the API from booting.
func (c *Config) DiditEnabled() bool {
	return strings.TrimSpace(c.DiditAPIKey) != ""
}

// DiditWebhookEnabled reports whether incoming webhooks can be authenticated.
func (c *Config) DiditWebhookEnabled() bool {
	return strings.TrimSpace(c.DiditWebhookSecret) != ""
}

// SocialLensEnabled reports whether the social metrics provider is configured.
// Missing credentials never block startup: creator onboarding still succeeds
// and the review is routed to manual review instead of auto-decision.
func (c *Config) SocialLensEnabled() bool {
	return strings.TrimSpace(c.SocialLensAPIKey) != ""
}

// FlutterwaveEnabled reports whether the credentials needed to call
// Flutterwave are configured. Missing credentials never block startup; the
// wallet ledger works without a payment provider and provider routes will
// answer 503 until keys are present.
func (c *Config) FlutterwaveEnabled() bool {
	return strings.TrimSpace(c.FlutterwaveSecretKey) != ""
}

// FlutterwaveWebhookEnabled reports whether incoming webhooks can be
// authenticated. Flutterwave uses the shared verif-hash secret.
func (c *Config) FlutterwaveWebhookEnabled() bool {
	return strings.TrimSpace(c.FlutterwaveWebhookHash) != ""
}

func (c *Config) IsProduction() bool {
	return strings.EqualFold(c.Env, "production")
}

func Load() (*Config, error) {
	if err := godotenv.Load(); err != nil {
		slog.Info("No .env file found; using environment variables")
	}

	smtpPort, err := strconv.Atoi(getEnv("SMTP_PORT", "1025"))
	if err != nil {
		return nil, fmt.Errorf("invalid SMTP_PORT: %w", err)
	}

	smtpTLS, err := strconv.ParseBool(getEnv("SMTP_TLS", "false"))
	if err != nil {
		return nil, fmt.Errorf("invalid SMTP_TLS: %w", err)
	}

	env := strings.ToLower(getEnv("APP_ENV", "development"))

	enableSwagger := env != "production"
	if raw := os.Getenv("ENABLE_SWAGGER"); raw != "" {
		enableSwagger, err = strconv.ParseBool(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid ENABLE_SWAGGER: %w", err)
		}
	}

	maxBodyBytes := int64(2 << 20) // 2 MiB; webhook decisions can be sizeable
	if raw := os.Getenv("MAX_BODY_BYTES"); raw != "" {
		maxBodyBytes, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || maxBodyBytes <= 0 {
			return nil, fmt.Errorf("invalid MAX_BODY_BYTES: %q", raw)
		}
	}

	rateLimits := defaultRateLimits(env)

	accessTokenTTLMinutes, err := envInt("ACCESS_TOKEN_TTL_MINUTES", DefaultAccessTokenTTLMinutes)
	if err != nil {
		return nil, err
	}
	refreshTokenTTLHours, err := envInt("REFRESH_TOKEN_TTL_HOURS", DefaultRefreshTokenTTLHours)
	if err != nil {
		return nil, err
	}
	rememberMeTTLDays, err := envInt("REMEMBER_ME_TTL_DAYS", DefaultRememberMeTTLDays)
	if err != nil {
		return nil, err
	}

	if rateLimits.GlobalPerMinute, err = envInt("RATE_LIMIT_GLOBAL_PER_MINUTE", rateLimits.GlobalPerMinute); err != nil {
		return nil, err
	}
	if rateLimits.OnboardingPerHour, err = envInt("RATE_LIMIT_ONBOARDING_PER_HOUR", rateLimits.OnboardingPerHour); err != nil {
		return nil, err
	}
	if rateLimits.VerificationPerHour, err = envInt("RATE_LIMIT_VERIFICATION_PER_HOUR", rateLimits.VerificationPerHour); err != nil {
		return nil, err
	}
	if rateLimits.LoginPerMinute, err = envInt("RATE_LIMIT_LOGIN_PER_MINUTE", rateLimits.LoginPerMinute); err != nil {
		return nil, err
	}
	if rateLimits.RegisterPerHour, err = envInt("RATE_LIMIT_REGISTER_PER_HOUR", rateLimits.RegisterPerHour); err != nil {
		return nil, err
	}
	if rateLimits.ResendPerHour, err = envInt("RATE_LIMIT_RESEND_PER_HOUR", rateLimits.ResendPerHour); err != nil {
		return nil, err
	}
	if rateLimits.VerifyPer10Minutes, err = envInt("RATE_LIMIT_VERIFY_PER_10_MINUTES", rateLimits.VerifyPer10Minutes); err != nil {
		return nil, err
	}
	if rateLimits.ForgotPerHour, err = envInt("RATE_LIMIT_FORGOT_PER_HOUR", rateLimits.ForgotPerHour); err != nil {
		return nil, err
	}
	if rateLimits.ResetPerHour, err = envInt("RATE_LIMIT_RESET_PER_HOUR", rateLimits.ResetPerHour); err != nil {
		return nil, err
	}
	if rateLimits.RefreshPerMinute, err = envInt("RATE_LIMIT_REFRESH_PER_MINUTE", rateLimits.RefreshPerMinute); err != nil {
		return nil, err
	}
	if rateLimits.LogoutPerMinute, err = envInt("RATE_LIMIT_LOGOUT_PER_MINUTE", rateLimits.LogoutPerMinute); err != nil {
		return nil, err
	}

	payoutsEnabled, err := envBool("PAYOUTS_ENABLED", false)
	if err != nil {
		return nil, err
	}

	stablecoinPayoutsEnabled, err := envBool("PAYOUT_STABLECOIN_ENABLED", false)
	if err != nil {
		return nil, err
	}
	stablecoinFundingEnabled, err := envBool("STABLECOIN_FUNDING_ENABLED", false)
	if err != nil {
		return nil, err
	}
	payoutReferenceSuffix := strings.TrimSpace(os.Getenv("PAYOUT_REFERENCE_SUFFIX"))
	if payoutReferenceSuffix != "" {
		if len(payoutReferenceSuffix) > 32 {
			return nil, fmt.Errorf("invalid PAYOUT_REFERENCE_SUFFIX: must be at most 32 characters")
		}
		for i := 0; i < len(payoutReferenceSuffix); i++ {
			ch := payoutReferenceSuffix[i]
			if (ch < 'a' || ch > 'z') && (ch < 'A' || ch > 'Z') &&
				(ch < '0' || ch > '9') && ch != '_' && ch != '-' {
				return nil, fmt.Errorf("invalid PAYOUT_REFERENCE_SUFFIX: only letters, digits, _ and - are allowed")
			}
		}
	}

	autoApproveMin := DefaultCreatorAutoApproveMinScore
	if autoApproveMin, err = envInt("CREATOR_AUTO_APPROVE_MIN_SCORE", autoApproveMin); err != nil {
		return nil, err
	}
	if autoApproveMin > 100 {
		return nil, fmt.Errorf("invalid CREATOR_AUTO_APPROVE_MIN_SCORE: must be between 1 and 100")
	}

	autoDecideMinutes := DefaultCreatorReviewAutoDecideMinutes
	if autoDecideMinutes, err = envInt("CREATOR_REVIEW_AUTO_DECIDE_MINUTES", autoDecideMinutes); err != nil {
		return nil, err
	}

	jwtSecret := firstNonEmpty(os.Getenv("JWT_SECRET"), os.Getenv("JWTSecret"))
	if len(jwtSecret) < 32 {
		return nil, fmt.Errorf("JWT secret must be set and at least 32 bytes")
	}

	otpSecret := os.Getenv("OTP_SECRET")
	if len(otpSecret) < 32 {
		return nil, fmt.Errorf("OTP_SECRET must be set and at least 32 bytes")
	}

	dbURL := firstNonEmpty(os.Getenv("DATABASE_URL"), os.Getenv("DB_URL"))
	if dbURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}

	appURL := firstNonEmpty(os.Getenv("APP_URL"), os.Getenv("AppUrl"), "http://localhost:3000")
	flutterwaveRedirectURL := firstNonEmpty(
		strings.TrimSpace(os.Getenv("FLUTTERWAVE_REDIRECT_URL")),
		strings.TrimRight(appURL, "/")+"/wallet/topup/complete",
	)

	config := &Config{
		Env:                            env,
		Port:                           getEnv("PORT", "8000"),
		DbUrl:                          dbURL,
		RedisUrl:                       firstNonEmpty(os.Getenv("REDIS_URL"), os.Getenv("RedisUrl"), "redis://localhost:6379/0"),
		SMTPHost:                       getEnv("SMTP_HOST", "localhost"),
		SMTPPort:                       smtpPort,
		SMTPUser:                       os.Getenv("SMTP_USERNAME"),
		SMTPPass:                       os.Getenv("SMTP_PASSWORD"),
		SMTPTLS:                        smtpTLS,
		MailFrom:                       firstNonEmpty(os.Getenv("MAIL_FROM"), os.Getenv("SMTP_FROM"), "Top1 <noreply@top1.local>"),
		JWTSecret:                      jwtSecret,
		OTPSecret:                      otpSecret,
		AppUrl:                         appURL,
		AccessTokenTTLMinutes:          accessTokenTTLMinutes,
		RefreshTokenTTLHours:           refreshTokenTTLHours,
		RememberMeTTLDays:              rememberMeTTLDays,
		DiditAPIKey:                    firstNonEmpty(os.Getenv("DIDIT_API_KEY"), os.Getenv("DiditApiKey")),
		DiditWebhookSecret:             os.Getenv("DIDIT_WEBHOOK_SECRET"),
		DiditWorkflowID:                getEnv("DIDIT_WORKFLOW_ID", DefaultDiditWorkflowID),
		DiditKYBWorkflowID:             getEnv("DIDIT_KYB_WORKFLOW_ID", DefaultDiditKYBWorkflowID),
		DiditBaseURL:                   strings.TrimRight(getEnv("DIDIT_BASE_URL", DefaultDiditBaseURL), "/"),
		SocialLensAPIKey:               firstNonEmpty(os.Getenv("SOCIALENS_API_KEY"), os.Getenv("SocialLensAPIKey")),
		SocialLensBaseURL:              strings.TrimRight(getEnv("SOCIALENS_BASE_URL", DefaultSocialLensBaseURL), "/"),
		SocialLensDNSServer:            strings.TrimSpace(os.Getenv("SOCIALENS_DNS_SERVER")),
		AdminUserIDs:                   splitList(os.Getenv("ADMIN_USER_IDS")),
		CreatorAutoApproveMinScore:     autoApproveMin,
		CreatorReviewAutoDecideMinutes: autoDecideMinutes,
		FlutterwaveBaseURL:             strings.TrimRight(getEnv("FLUTTERWAVE_BASE_URL", DefaultFlutterwaveBaseURL), "/"),
		FlutterwavePublicKey:           strings.TrimSpace(os.Getenv("FLUTTERWAVE_PUBLIC_KEY")),
		FlutterwaveSecretKey:           strings.TrimSpace(os.Getenv("FLUTTERWAVE_SECRET_KEY")),
		FlutterwaveEncryptionKey:       strings.TrimSpace(os.Getenv("FLUTTERWAVE_ENCRYPTION_KEY")),
		FlutterwaveWebhookHash:         strings.TrimSpace(os.Getenv("FLUTTERWAVE_WEBHOOK_HASH")),
		FlutterwaveRedirectURL:         flutterwaveRedirectURL,
		FlutterwaveMerchantID:          strings.TrimSpace(os.Getenv("FLUTTERWAVE_MERCHANT_ID")),
		PaymentsEncryptionKey:          strings.TrimSpace(os.Getenv("PAYMENTS_ENCRYPTION_KEY")),
		PayoutsEnabled:                 payoutsEnabled,
		PayoutCorridors:                splitList(os.Getenv("PAYOUT_CORRIDORS")),
		PayoutReferenceSuffix:          payoutReferenceSuffix,
		StablecoinPayoutsEnabled:       stablecoinPayoutsEnabled,
		StablecoinFundingEnabled:       stablecoinFundingEnabled,
		TrustedProxies:                 splitList(os.Getenv("TRUSTED_PROXIES")),
		CORSAllowedOrigins:             splitListWithDefault(os.Getenv("CORS_ALLOWED_ORIGINS"), "http://localhost:3000"),
		EnableSwagger:                  enableSwagger,
		MaxBodyBytes:                   maxBodyBytes,
		RateLimits:                     rateLimits,
	}

	return config, nil
}

func splitList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}

	parts := strings.Split(raw, ",")
	values := make([]string, 0, len(parts))

	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			values = append(values, part)
		}
	}

	return values
}

func splitListWithDefault(raw, fallback string) []string {
	values := splitList(raw)
	if len(values) == 0 {
		return []string{fallback}
	}
	return values
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func getEnv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func envBool(key string, fallback bool) (bool, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}

	value, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("invalid %s: %q", key, raw)
	}

	return value, nil
}

func envInt(key string, fallback int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}

	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		return 0, fmt.Errorf("invalid %s: %q", key, raw)
	}

	return value, nil
}

func defaultRateLimits(env string) RateLimits {
	if strings.EqualFold(env, "production") {
		return RateLimits{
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
	}

	return RateLimits{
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
}
