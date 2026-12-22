package services

import (
	"context"
	"log/slog"
	"time"

	"top1/internal/models"
	"top1/internal/repo"
	"top1/internal/services/mail"
	"top1/internal/tasks"
	"top1/internal/utils"
)

const creatorApplicationEmailType = "creator_application_received"

var (
	ErrCreatorProfileExists   = repo.ErrCreatorProfileExists
	ErrCreatorProfileNotFound = repo.ErrCreatorProfileNotFound
)

type CreatorService struct {
	creatorRepo *repo.CreatorRepository
	authRepo    *repo.AuthRepository
	taskClient  *tasks.Client
}

func NewCreatorService(
	creatorRepo *repo.CreatorRepository,
	authRepo *repo.AuthRepository,
	taskClient *tasks.Client,
) *CreatorService {
	return &CreatorService{
		creatorRepo: creatorRepo,
		authRepo:    authRepo,
		taskClient:  taskClient,
	}
}

func (s *CreatorService) Onboard(
	ctx context.Context,
	userID string,
	input models.CreatorOnboarding,
) (*models.CreatorProfile, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	normalized, err := utils.NormalizeAndValidateCreatorOnboarding(input)
	if err != nil {
		return nil, err
	}

	profile, err := s.creatorRepo.CreateOnboarding(ctx, userID, normalized)
	if err != nil {
		return nil, err
	}

	s.sendApplicationReceivedEmail(ctx, userID, profile)
	s.enqueueCreatorEnrichment(ctx, profile)

	return profile, nil
}

func (s *CreatorService) enqueueCreatorEnrichment(
	ctx context.Context,
	profile *models.CreatorProfile,
) {
	if s.taskClient == nil {
		return
	}

	if err := s.taskClient.EnqueueCreatorEnrich(ctx, profile.ID.String()); err != nil {
		// The review row stays in 'fetching'; the worker sweeper re-enqueues
		// stale reviews. Enrichment problems never fail onboarding.
		slog.Error("creator_review.enrich_enqueue_failed",
			"profile_id", profile.ID.String(),
			"error", err,
		)
		return
	}

	slog.Info("creator_review.enrich_enqueued",
		"profile_id", profile.ID.String(),
	)
}

func (s *CreatorService) GetMe(
	ctx context.Context,
	userID string,
) (*models.CreatorProfile, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	return s.creatorRepo.GetByUserID(ctx, userID)
}

func (s *CreatorService) sendApplicationReceivedEmail(
	ctx context.Context,
	userID string,
	profile *models.CreatorProfile,
) {
	user, err := s.authRepo.GetUserByID(ctx, userID)
	if err != nil {
		slog.Error("creator_application.email_user_lookup_failed",
			"user_id", userID,
			"error", err,
		)
		return
	}

	body, err := mail.RenderCreatorApplicationReceivedEmail(
		mail.CreatorApplicationReceivedEmailData{
			DisplayName: profile.DisplayName,
			ReferenceID: profile.ID.String(),
		},
	)
	if err != nil {
		slog.Error("creator_application.email_render_failed",
			"user_id", userID,
			"profile_id", profile.ID.String(),
			"error", err,
		)
		return
	}

	_, err = s.taskClient.SendEmail(
		ctx,
		"creator-application-received:"+profile.ID.String(),
		creatorApplicationEmailType,
		user.Email,
		"We've received your Top1 creator profile",
		body,
		true,
	)
	if err != nil {
		// The profile already exists and remains pending review. A missing
		// acknowledgement email must not fail the onboarding request.
		slog.Error("creator_application.email_enqueue_failed",
			"user_id", userID,
			"profile_id", profile.ID.String(),
			"error", err,
		)
		return
	}

	slog.Info("creator_application.email_queued",
		"user_id", userID,
		"profile_id", profile.ID.String(),
	)
}
