package services

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"top1/internal/config"
	"top1/internal/models"
	"top1/internal/repo"
	"top1/internal/services/mail"
	"top1/internal/tasks"
	"top1/internal/utils"
)

const businessApplicationEmailType = "business_application_received"

var ErrBusinessProfileNotFound = repo.ErrBusinessProfileNotFound

type BusinessService struct {
	businessRepo *repo.BusinessRepository
	authRepo     *repo.AuthRepository
	taskClient   *tasks.Client
	cfg          *config.Config
}

func NewBusinessService(
	businessRepo *repo.BusinessRepository,
	authRepo *repo.AuthRepository,
	taskClient *tasks.Client,
	cfg *config.Config,
) *BusinessService {
	return &BusinessService{
		businessRepo: businessRepo,
		authRepo:     authRepo,
		taskClient:   taskClient,
		cfg:          cfg,
	}
}

func (s *BusinessService) Onboard(
	ctx context.Context,
	userID string,
	input models.BusinessOnboarding,
) (*models.BusinessProfile, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	normalized, err := utils.NormalizeAndValidateBusinessOnboarding(input)
	if err != nil {
		return nil, err
	}

	profile, err := s.businessRepo.CreateOnboarding(ctx, userID, normalized)
	if err != nil {
		return nil, err
	}

	s.sendApplicationReceivedEmail(ctx, userID, profile)

	return profile, nil
}

func (s *BusinessService) List(
	ctx context.Context,
	userID string,
) ([]models.BusinessProfile, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	return s.businessRepo.ListByUserID(ctx, userID)
}

func (s *BusinessService) Get(
	ctx context.Context,
	userID string,
	businessID string,
) (*models.BusinessProfile, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	return s.businessRepo.GetByID(ctx, userID, businessID)
}

func (s *BusinessService) sendApplicationReceivedEmail(
	ctx context.Context,
	userID string,
	profile *models.BusinessProfile,
) {
	user, err := s.authRepo.GetUserByID(ctx, userID)
	if err != nil {
		slog.Error("business_application.email_user_lookup_failed",
			"user_id", userID,
			"error", err,
		)
		return
	}

	profileURL := strings.TrimRight(s.cfg.AppUrl, "/") +
		"/business/" + profile.ID.String()

	body, err := mail.RenderBusinessApplicationReceivedEmail(
		mail.BusinessApplicationReceivedEmailData{
			FirstName:   user.FirstName,
			DisplayName: profile.DisplayName,
			ReferenceID: profile.ID.String(),
			ProfileURL:  profileURL,
		},
	)
	if err != nil {
		slog.Error("business_application.email_render_failed",
			"user_id", userID,
			"profile_id", profile.ID.String(),
			"error", err,
		)
		return
	}

	_, err = s.taskClient.SendEmail(
		ctx,
		"business-application-received:"+profile.ID.String(),
		businessApplicationEmailType,
		user.Email,
		"Your Top1 business is live — unlock higher campaigns",
		body,
		true,
	)
	if err != nil {
		// The business already exists and is active at Tier 1. A missing
		// acknowledgement email must not fail the onboarding request.
		slog.Error("business_application.email_enqueue_failed",
			"user_id", userID,
			"profile_id", profile.ID.String(),
			"error", err,
		)
		return
	}

	slog.Info("business_application.email_queued",
		"user_id", userID,
		"profile_id", profile.ID.String(),
	)
}
