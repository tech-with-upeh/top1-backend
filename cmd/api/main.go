// @title           Top1 API
// @version         1.0
// @description     Top1 Backend API documentation.
// @host            localhost:8000
// @BasePath        /
// @schemes         http https
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "top1/docs"
	"top1/internal/config"
	"top1/internal/db"
	"top1/internal/handlers"
	authHandlers "top1/internal/handlers/auth"
	"top1/internal/middleware"
	"top1/internal/repo"
	"top1/internal/services"
	"top1/internal/services/didit"
	"top1/internal/services/flutterwave"
	"top1/internal/services/sociallens"
	"top1/internal/tasks"
	"top1/internal/utils"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis_rate/v10"
	"github.com/redis/go-redis/v9"

	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

func main() {
	if err := run(); err != nil {
		slog.Error("API stopped with error", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	if cfg.IsProduction() {
		gin.SetMode(gin.ReleaseMode)
	}

	pool, err := db.Connect(cfg.DbUrl)
	if err != nil {
		return fmt.Errorf("connect database: %w", err)
	}
	defer pool.Close()

	taskService, err := tasks.NewClient(cfg.RedisUrl)
	if err != nil {
		return fmt.Errorf("connect task queue: %w", err)
	}
	defer taskService.Close()

	redisOptions, err := redis.ParseURL(cfg.RedisUrl)
	if err != nil {
		return fmt.Errorf("parse redis url: %w", err)
	}

	redisClient := redis.NewClient(redisOptions)
	defer redisClient.Close()

	pingCtx, pingCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer pingCancel()

	if err := redisClient.Ping(pingCtx).Err(); err != nil {
		return fmt.Errorf("connect redis: %w", err)
	}

	limiter := redis_rate.NewLimiter(redisClient)
	rateLimits := cfg.RateLimits
	utilService := utils.NewUtilService(cfg)
	authRepo := repo.NewAuthRepository(pool)
	authService := services.NewAuthService(
		authRepo,
		taskService,
		utilService,
		cfg,
		redisClient,
	)
	authHandler := authHandlers.NewAuthHandler(authService)
	userService := services.NewUserService(authRepo)
	userHandler := handlers.NewUserHandler(userService)
	creatorRepo := repo.NewCreatorRepository(pool)
	creatorService := services.NewCreatorService(
		creatorRepo,
		authRepo,
		taskService,
	)
	creatorHandler := handlers.NewCreatorHandler(creatorService)
	creatorReviewRepo := repo.NewCreatorReviewRepository(pool)
	socialLensClient := sociallens.NewClient(
		cfg.SocialLensAPIKey,
		cfg.SocialLensBaseURL,
		cfg.SocialLensDNSServer,
	)
	creatorReviewService := services.NewCreatorReviewService(
		creatorRepo,
		creatorReviewRepo,
		authRepo,
		taskService,
		socialLensClient,
		cfg,
	)
	creatorReviewHandler := handlers.NewCreatorReviewHandler(creatorReviewService)
	businessRepo := repo.NewBusinessRepository(pool)
	businessService := services.NewBusinessService(
		businessRepo,
		authRepo,
		taskService,
		cfg,
	)
	businessHandler := handlers.NewBusinessHandler(businessService)
	memberRepo := repo.NewMemberRepository(pool)
	verificationRepo := repo.NewVerificationRepository(pool)
	verificationService := services.NewVerificationService(
		didit.NewClient(cfg.DiditAPIKey, cfg.DiditBaseURL),
		verificationRepo,
		businessRepo,
		memberRepo,
		authRepo,
		taskService,
		cfg,
	)
	verificationHandler := handlers.NewVerificationHandler(verificationService)
	diditWebhookHandler := handlers.NewDiditWebhookHandler(verificationService)
	profileService := services.NewProfileService(
		businessRepo,
		creatorRepo,
		verificationRepo,
	)
	profileHandler := handlers.NewProfileHandler(profileService)
	ledgerRepo := repo.NewLedgerRepository(pool)
	ledgerService := services.NewLedgerService(ledgerRepo)
	ledgerService.SetAuthRepository(authRepo)
	walletHandler := handlers.NewWalletHandler(ledgerService)
	flutterwaveClient := flutterwave.NewClient(
		cfg.FlutterwaveSecretKey,
		cfg.FlutterwavePublicKey,
		cfg.FlutterwaveEncryptionKey,
		cfg.FlutterwaveWebhookHash,
		cfg.FlutterwaveBaseURL,
	)
	flutterwaveRepo := repo.NewFlutterwaveRepository(pool)
	flutterwaveWebhookService := services.NewFlutterwaveWebhookService(
		flutterwaveRepo,
		ledgerRepo,
		ledgerService,
		flutterwaveClient,
		taskService,
	)
	flutterwaveWebhookHandler := handlers.NewFlutterwaveWebhookHandler(
		flutterwaveWebhookService,
	)
	virtualAccountService := services.NewFlutterwaveVirtualAccountService(
		flutterwaveRepo,
		authRepo,
		flutterwaveClient,
		cfg.PaymentsEncryptionKey,
	)
	virtualAccountHandler := handlers.NewVirtualAccountHandler(virtualAccountService)
	paymentIntentService := services.NewPaymentIntentService(
		flutterwaveRepo,
		authRepo,
		flutterwaveClient,
		cfg.FlutterwaveRedirectURL,
	)
	paymentIntentHandler := handlers.NewPaymentIntentHandler(paymentIntentService)
	campaignService := services.NewCampaignService(
		repo.NewCampaignRepository(pool),
		ledgerRepo,
		ledgerService,
		authRepo,
	)
	campaignHandler := handlers.NewCampaignHandler(campaignService)
	payoutService := services.NewPayoutService(
		repo.NewPayoutRepository(pool),
		ledgerRepo,
		ledgerService,
		flutterwaveClient,
		cfg.PaymentsEncryptionKey,
		cfg.PayoutsEnabled,
		cfg.PayoutCorridors,
		cfg.StablecoinPayoutsEnabled,
		cfg.PayoutReferenceSuffix,
	)
	payoutService.SetStablecoinMerchantID(cfg.FlutterwaveMerchantID)
	flutterwaveWebhookService.SetPayoutReconciler(payoutService)
	stablecoinService := services.NewStablecoinService(
		repo.NewStablecoinRepository(pool),
		authRepo,
		ledgerRepo,
		ledgerService,
		flutterwaveClient,
		cfg.FlutterwaveMerchantID,
		cfg.StablecoinFundingEnabled,
		cfg.PayoutReferenceSuffix,
	)
	flutterwaveWebhookService.SetConversionReconciler(stablecoinService)
	stablecoinHandler := handlers.NewStablecoinHandler(stablecoinService)
	walletDepositService := services.NewWalletDepositService(
		paymentIntentService,
		virtualAccountService,
		stablecoinService,
	)
	walletDepositHandler := handlers.NewWalletDepositHandler(walletDepositService)
	payoutHandler := handlers.NewPayoutHandler(payoutService)
	financeService := services.NewFinanceService(
		repo.NewFinanceRepository(pool),
		payoutService,
	)
	financeHandler := handlers.NewFinanceHandler(financeService)
	healthHandler := handlers.NewHealthHandler(pool, redisClient)

	if !cfg.DiditEnabled() {
		slog.Warn("DIDIT_API_KEY is not set; verification routes (tier 2 and tier 3) will answer 503")
	}
	if !cfg.DiditWebhookEnabled() {
		slog.Warn("DIDIT_WEBHOOK_SECRET is not set; Didit webhooks will answer 503")
	}
	if !cfg.SocialLensEnabled() {
		slog.Warn("SOCIALENS_API_KEY is not set; creator reviews will go to manual review without metrics")
	}
	if len(cfg.AdminUserIDs) == 0 {
		slog.Warn("ADMIN_USER_IDS is not set; creator review admin routes will deny every user")
	}
	if !cfg.FlutterwaveEnabled() {
		slog.Warn("FLUTTERWAVE_SECRET_KEY is not set; payment provider operations are disabled (wallet ledger still works)")
	}
	if !cfg.FlutterwaveWebhookEnabled() {
		slog.Warn("FLUTTERWAVE_WEBHOOK_HASH is not set; Flutterwave webhooks will answer 503")
	}
	if cfg.PaymentsEncryptionKey == "" {
		slog.Warn("PAYMENTS_ENCRYPTION_KEY is not set; virtual account provisioning and payouts will answer 503")
	}
	if cfg.PayoutsEnabled && len(cfg.PayoutCorridors) == 0 {
		slog.Warn("PAYOUTS_ENABLED is true but PAYOUT_CORRIDORS is empty; all payout corridors will be rejected")
	}
	if (cfg.StablecoinFundingEnabled || cfg.StablecoinPayoutsEnabled) && cfg.FlutterwaveMerchantID == "" {
		slog.Warn("FLUTTERWAVE_MERCHANT_ID is not set; stablecoin conversions and payouts will answer 503")
	}

	router := gin.New()
	router.Use(gin.Logger(), gin.Recovery())
	if err := router.SetTrustedProxies(cfg.TrustedProxies); err != nil {
		return fmt.Errorf("configure trusted proxies: %w", err)
	}
	router.Use(
		middleware.SecurityHeaders(cfg.IsProduction()),
		middleware.CORS(cfg.CORSAllowedOrigins),
		middleware.BodyLimit(cfg.MaxBodyBytes),
		middleware.RateLimit(limiter, redis_rate.PerMinute(rateLimits.GlobalPerMinute)),
	)

	router.GET("/livez", healthHandler.Live)
	router.GET("/readyz", healthHandler.Ready)
	router.GET("/health", healthHandler.Ready)
	router.GET("/healthz", healthHandler.Ready)

	v1 := router.Group("/api/v1")

	v1.GET("/", healthHandler.HealthCheck)

	if cfg.EnableSwagger {
		v1.GET("/docs/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))
	}

	v1.POST("/register",
		middleware.RateLimitWithPrefix(limiter, redis_rate.PerHour(rateLimits.RegisterPerHour), "register"),
		authHandler.Register,
	)
	v1.POST("/resend-verification",
		middleware.RateLimitWithPrefix(limiter, redis_rate.PerHour(rateLimits.ResendPerHour), "resend"),
		authHandler.ResendVerification,
	)
	v1.POST("/login",
		middleware.RateLimitWithPrefix(limiter, redis_rate.PerMinute(rateLimits.LoginPerMinute), "login"),
		authHandler.Login,
	)
	v1.POST("/logout",
		middleware.RateLimitWithPrefix(limiter, redis_rate.PerMinute(rateLimits.LogoutPerMinute), "logout"),
		authHandler.Logout,
	)
	v1.POST("/refresh",
		middleware.RateLimitWithPrefix(limiter, redis_rate.PerMinute(rateLimits.RefreshPerMinute), "refresh"),
		authHandler.Refresh,
	)
	v1.POST("/verify-otp",
		middleware.RateLimitWithPrefix(
			limiter,
			redis_rate.Limit{Rate: rateLimits.VerifyPer10Minutes, Burst: rateLimits.VerifyPer10Minutes, Period: 10 * time.Minute},
			"verify",
		),
		authHandler.VerifyOTPCode,
	)
	v1.POST("/verify-token",
		middleware.RateLimitWithPrefix(
			limiter,
			redis_rate.Limit{Rate: rateLimits.VerifyPer10Minutes, Burst: rateLimits.VerifyPer10Minutes, Period: 10 * time.Minute},
			"verify",
		),
		authHandler.VerifyTokenCode,
	)
	v1.POST("/forgot-password",
		middleware.RateLimitWithPrefix(limiter, redis_rate.PerHour(rateLimits.ForgotPerHour), "forgot"),
		authHandler.ForgotPassword,
	)
	v1.POST("/reset-password",
		middleware.RateLimitWithPrefix(limiter, redis_rate.PerHour(rateLimits.ResetPerHour), "reset"),
		authHandler.ResetPassword,
	)

	users := v1.Group("/users")
	users.Use(middleware.AuthMiddleware(utilService))
	{
		users.GET("/me", userHandler.GetMe)
	}

	creators := v1.Group("/creators")
	creators.Use(middleware.AuthMiddleware(utilService))
	{
		creators.POST(
			"/onboarding",
			middleware.RateLimitWithPrefix(
				limiter,
				redis_rate.PerHour(rateLimits.OnboardingPerHour),
				"creator-onboarding",
			),
			creatorHandler.Onboard,
		)
		creators.GET("/me", creatorHandler.GetMe)
	}

	businesses := v1.Group("/businesses")
	businesses.Use(middleware.AuthMiddleware(utilService))
	{
		businesses.POST(
			"/onboarding",
			middleware.RateLimitWithPrefix(
				limiter,
				redis_rate.PerHour(rateLimits.OnboardingPerHour),
				"business-onboarding",
			),
			businessHandler.Onboard,
		)
		businesses.GET("", businessHandler.List)
		businesses.GET("/:id", businessHandler.Get)
		// Representative routes are canonical; /owner is kept as an alias so
		// existing clients keep working through the rename.
		for _, prefix := range []string{"representative", "owner"} {
			businesses.POST(
				"/:id/verifications/"+prefix+"/session",
				middleware.RateLimitWithPrefix(
					limiter,
					redis_rate.PerHour(rateLimits.VerificationPerHour),
					"representative-verification",
				),
				verificationHandler.StartRepresentativeVerification,
			)
			businesses.GET(
				"/:id/verifications/"+prefix,
				verificationHandler.GetRepresentativeVerification,
			)
			businesses.POST(
				"/:id/verifications/"+prefix+"/refresh",
				verificationHandler.RefreshRepresentativeVerification,
			)
		}

		// Tier 3: business (legal entity) verification via Didit KYB.
		businesses.POST(
			"/:id/verifications/business/session",
			middleware.RateLimitWithPrefix(
				limiter,
				redis_rate.PerHour(rateLimits.VerificationPerHour),
				"business-verification",
			),
			verificationHandler.StartBusinessVerification,
		)
		businesses.GET(
			"/:id/verifications/business",
			verificationHandler.GetBusinessVerification,
		)
		businesses.POST(
			"/:id/verifications/business/refresh",
			verificationHandler.RefreshBusinessVerification,
		)
	}

	profiles := v1.Group("/profile")
	profiles.Use(middleware.AuthMiddleware(utilService))
	{
		profiles.GET("", profileHandler.List)
	}

	wallet := v1.Group("/wallet")
	wallet.Use(middleware.AuthMiddleware(utilService))
	{
		// Wallet (core): balance and ledger activity.
		wallet.GET("", walletHandler.GetWallets)
		wallet.GET("/transactions", walletHandler.ListTransactions)
		wallet.GET("/transactions/:id", walletHandler.GetTransaction)
		wallet.GET("/transactions/:id/receipt", walletHandler.GetTransactionReceipt)

		// Deposits: fiat checkout intents, NGN virtual accounts, external
		// USDT/USDC deposits, and crypto-deposit conversions.
		deposits := wallet.Group("/deposits")
		deposits.GET("", walletDepositHandler.List)
		deposits.GET("/payment-intents", paymentIntentHandler.List)
		deposits.POST(
			"/payment-intents",
			middleware.RateLimitWithPrefix(
				limiter,
				redis_rate.PerHour(rateLimits.VerificationPerHour),
				"payment-intent-create",
			),
			paymentIntentHandler.Create,
		)
		deposits.GET("/payment-intents/:id", paymentIntentHandler.Get)
		deposits.POST(
			"/payment-intents/:id/checkout",
			middleware.RateLimitWithPrefix(
				limiter,
				redis_rate.PerHour(rateLimits.VerificationPerHour),
				"payment-intent-checkout",
			),
			paymentIntentHandler.InitializeCheckout,
		)
		deposits.GET("/virtual-account", virtualAccountHandler.Get)
		deposits.POST(
			"/virtual-account",
			middleware.RateLimitWithPrefix(
				limiter,
				redis_rate.PerHour(rateLimits.VerificationPerHour),
				"virtual-account-provisioning",
			),
			virtualAccountHandler.Provision,
		)
		deposits.GET("/virtual-account/deposits", virtualAccountHandler.ListDeposits)
		deposits.GET("/crypto-addresses", stablecoinHandler.GetDepositAddresses)
		deposits.POST(
			"/crypto",
			middleware.RateLimitWithPrefix(
				limiter,
				redis_rate.PerHour(rateLimits.VerificationPerHour),
				"crypto-deposit-create",
			),
			stablecoinHandler.CreateCryptoDeposit,
		)
		deposits.GET("/crypto", stablecoinHandler.ListCryptoDeposits)
		deposits.GET("/crypto/:id", stablecoinHandler.GetCryptoDeposit)
		deposits.GET("/conversions", stablecoinHandler.ListConversions)
		deposits.GET("/conversions/:id", stablecoinHandler.GetConversion)
		deposits.POST("/conversions/:id/refresh", stablecoinHandler.RefreshConversion)

		// Withdrawals: payout quotes, creation, history, and reconciliation.
		withdrawals := wallet.Group("/withdrawals")
		withdrawals.POST("/quote", payoutHandler.Quote)
		withdrawals.POST(
			"",
			middleware.RateLimitWithPrefix(
				limiter,
				redis_rate.PerHour(rateLimits.VerificationPerHour),
				"payout-create",
			),
			payoutHandler.Create,
		)
		withdrawals.GET("", payoutHandler.List)
		withdrawals.GET("/:id", payoutHandler.Get)
		withdrawals.POST("/:id/refresh", payoutHandler.Refresh)

		// Legacy aliases kept for backward compatibility.
		wallet.GET("/virtual-account", virtualAccountHandler.Get)
		wallet.POST(
			"/virtual-account",
			middleware.RateLimitWithPrefix(
				limiter,
				redis_rate.PerHour(rateLimits.VerificationPerHour),
				"virtual-account-provisioning",
			),
			virtualAccountHandler.Provision,
		)
		wallet.GET("/crypto-deposit-addresses", stablecoinHandler.GetDepositAddresses)
		wallet.POST(
			"/crypto-deposits",
			middleware.RateLimitWithPrefix(
				limiter,
				redis_rate.PerHour(rateLimits.VerificationPerHour),
				"crypto-deposit-create",
			),
			stablecoinHandler.CreateCryptoDeposit,
		)
		wallet.GET("/crypto-deposits", stablecoinHandler.ListCryptoDeposits)
		wallet.GET("/crypto-deposits/:id", stablecoinHandler.GetCryptoDeposit)
		wallet.GET("/conversions", stablecoinHandler.ListConversions)
		wallet.GET("/conversions/:id", stablecoinHandler.GetConversion)
		wallet.POST("/conversions/:id/refresh", stablecoinHandler.RefreshConversion)
		wallet.GET("/payment-intents", paymentIntentHandler.List)
		wallet.POST(
			"/payment-intents",
			middleware.RateLimitWithPrefix(
				limiter,
				redis_rate.PerHour(rateLimits.VerificationPerHour),
				"payment-intent-create",
			),
			paymentIntentHandler.Create,
		)
		wallet.GET("/payment-intents/:id", paymentIntentHandler.Get)
		wallet.POST(
			"/payment-intents/:id/checkout",
			middleware.RateLimitWithPrefix(
				limiter,
				redis_rate.PerHour(rateLimits.VerificationPerHour),
				"payment-intent-checkout",
			),
			paymentIntentHandler.InitializeCheckout,
		)
		wallet.POST("/payouts/quote", payoutHandler.Quote)
		wallet.POST(
			"/payouts",
			middleware.RateLimitWithPrefix(
				limiter,
				redis_rate.PerHour(rateLimits.VerificationPerHour),
				"payout-create",
			),
			payoutHandler.Create,
		)
		wallet.GET("/payouts", payoutHandler.List)
		wallet.GET("/payouts/:id", payoutHandler.Get)
		wallet.POST("/payouts/:id/refresh", payoutHandler.Refresh)
	}

	campaigns := v1.Group("/campaigns")
	campaigns.Use(middleware.AuthMiddleware(utilService))
	{
		campaigns.GET("", campaignHandler.List)
		campaigns.POST(
			"",
			middleware.RateLimitWithPrefix(
				limiter,
				redis_rate.PerHour(rateLimits.VerificationPerHour),
				"campaign-create",
			),
			campaignHandler.Create,
		)
		campaigns.GET("/:id", campaignHandler.Get)
		campaigns.POST("/:id/fund", campaignHandler.Fund)
		campaigns.POST("/:id/close", campaignHandler.Close)
		campaigns.GET("/:id/awards", campaignHandler.ListAwards)
	}

	admin := v1.Group("/admin")
	admin.Use(middleware.AuthMiddleware(utilService), middleware.RequireAdmin(cfg.AdminUserIDs))
	{
		admin.GET("/creator-reviews", creatorReviewHandler.List)
		admin.GET("/creator-reviews/:id", creatorReviewHandler.Get)
		admin.POST("/creator-reviews/:id/approve", creatorReviewHandler.Approve)
		admin.POST("/creator-reviews/:id/reject", creatorReviewHandler.Reject)
		admin.POST("/campaigns/:id/awards", campaignHandler.Award)
		admin.GET("/payments/intents", financeHandler.ListPaymentIntents)
		admin.GET("/payments/webhooks", financeHandler.ListWebhookEvents)
		admin.GET("/payments/summary", financeHandler.Summary)
		admin.GET("/payouts", payoutHandler.AdminList)
		admin.POST("/payouts/:id/refresh", payoutHandler.AdminRefresh)
	}

	// Didit and Flutterwave deliver webhooks here. Authentication is on the
	// provider signature/hash, not a bearer token, so these routes stay public.
	v1.POST("/webhooks/didit", diditWebhookHandler.Handle)
	v1.POST("/webhooks/flutterwave", flutterwaveWebhookHandler.Handle)

	server := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           router,
		ReadTimeout:       15 * time.Second,
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	serverErr := make(chan error, 1)

	go func() {
		slog.Info("Starting HTTP server", "port", cfg.Port, "env", cfg.Env)

		if err := server.ListenAndServe(); err != nil &&
			!errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-serverErr:
		return fmt.Errorf("http server: %w", err)
	case <-quit:
		slog.Info("Shutting down server...")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("graceful shutdown: %w", err)
	}

	slog.Info("Server stopped")

	return nil
}
