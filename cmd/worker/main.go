package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"top1/internal/config"
	"top1/internal/db"
	"top1/internal/repo"
	"top1/internal/services"
	"top1/internal/services/flutterwave"
	"top1/internal/services/mail"
	"top1/internal/services/sociallens"
	"top1/internal/tasks"

	"github.com/hibiken/asynq"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("Failed to load config", "error", err)
		os.Exit(1)
	}

	pool, err := db.Connect(cfg.DbUrl)
	if err != nil {
		slog.Error("Failed to connect to db", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	mailCfg := mail.MailConfig{
		Host:     cfg.SMTPHost,
		Port:     cfg.SMTPPort,
		Username: cfg.SMTPUser,
		Password: cfg.SMTPPass,
		TLS:      cfg.SMTPTLS,
		From:     cfg.MailFrom,
	}
	mailService, err := mail.NewMailService(mailCfg)
	if err != nil {
		slog.Error("Failed to setup Mail Service", "error", err)
		os.Exit(1)
	}

	authRepo := repo.NewAuthRepository(pool)

	taskClient, err := tasks.NewClient(cfg.RedisUrl)
	if err != nil {
		slog.Error("Failed to create task client", "error", err)
		os.Exit(1)
	}
	defer taskClient.Close()

	creatorRepo := repo.NewCreatorRepository(pool)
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
		taskClient,
		socialLensClient,
		cfg,
	)
	if !cfg.SocialLensEnabled() {
		slog.Warn("SOCIALENS_API_KEY is not set; creator reviews will go to manual review without metrics")
	}

	ledgerRepo := repo.NewLedgerRepository(pool)
	ledgerService := services.NewLedgerService(ledgerRepo)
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
		taskClient,
	)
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
	if !cfg.FlutterwaveEnabled() {
		slog.Warn("FLUTTERWAVE_SECRET_KEY is not set; Flutterwave webhook verification will fail until configured")
	}

	mux := asynq.NewServeMux()
	emailHandler := tasks.NewEmailHandler(authRepo, mailService)
	mux.HandleFunc(tasks.TypeSendEmail, emailHandler.HandleSendEmail)
	creatorReviewHandler := tasks.NewCreatorReviewHandler(creatorReviewService)
	mux.HandleFunc(tasks.TypeCreatorEnrich, creatorReviewHandler.HandleCreatorEnrich)
	mux.HandleFunc(tasks.TypeCreatorAutoDecide, creatorReviewHandler.HandleCreatorAutoDecide)
	flutterwaveWebhookHandler := tasks.NewFlutterwaveWebhookHandler(
		flutterwaveWebhookService,
	)
	mux.HandleFunc(tasks.TypeFlutterwaveWebhook, flutterwaveWebhookHandler.Handle)

	redisOpt, err := asynq.ParseRedisURI(cfg.RedisUrl)
	if err != nil {
		slog.Error("Failed to parse Redis URL", "error", err)
		os.Exit(1)
	}

	server := asynq.NewServer(
		redisOpt,
		asynq.Config{
			Queues: map[string]int{
				tasks.QueueEmails:              1,
				tasks.QueueCreatorReviews:      2,
				tasks.QueueFlutterwaveWebhooks: 3,
				"default":                      1,
			},
		},
	)

	ctx, stop := signal.NotifyContext(
		context.Background(),
		syscall.SIGINT,
		syscall.SIGTERM,
	)
	defer stop()

	go runCleanup(ctx, authRepo)
	go runCreatorReviewSweep(ctx, creatorReviewService)
	go runPayoutReconciliation(ctx, payoutService)
	go runConversionReconciliation(ctx, stablecoinService)

	serverErr := make(chan error, 1)

	go func() {
		slog.Info("Starting worker")
		serverErr <- server.Run(mux)
	}()

	select {
	case err := <-serverErr:
		if err != nil {
			slog.Error("Worker stopped", "error", err)
			os.Exit(1)
		}
	case <-ctx.Done():
		slog.Info("Shutting down worker...")
		server.Shutdown()
	}

	slog.Info("Worker stopped")
}

func runCleanup(ctx context.Context, authRepo *repo.AuthRepository) {
	run := func() {
		cleanupCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()

		counts, err := authRepo.CleanupExpired(cleanupCtx)
		if err != nil {
			slog.Error("auth cleanup failed", "error", err)
			return
		}

		slog.Info("auth cleanup complete", "deleted", counts)
	}

	run()

	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}

func runCreatorReviewSweep(ctx context.Context, service *services.CreatorReviewService) {
	run := func() {
		sweepCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()

		service.Sweep(sweepCtx)
	}

	// Recover overdue deadlines and stale enrichment jobs right away after a
	// restart, then check every few minutes.
	run()

	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}

func runConversionReconciliation(ctx context.Context, service *services.StablecoinService) {
	run := func() {
		sweepCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		count, err := service.ReconcileProcessingConversions(sweepCtx)
		if err != nil {
			slog.Warn("conversion reconciliation sweep failed", "error", err)
			return
		}
		if count > 0 {
			slog.Info("conversion reconciliation sweep complete", "checked", count)
		}
	}
	run()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}

func runPayoutReconciliation(ctx context.Context, service *services.PayoutService) {
	run := func() {
		sweepCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()

		count, err := service.ReconcileProcessingPayouts(sweepCtx)
		if err != nil {
			slog.Warn("payout reconciliation sweep failed", "error", err)
			return
		}
		if count > 0 {
			slog.Info("payout reconciliation sweep complete", "checked", count)
		}
	}

	run()

	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}
