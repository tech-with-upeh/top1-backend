package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"uuid"

	"top1/internal/config"
	"top1/internal/models"
	"top1/internal/repo"
	"top1/internal/services/mail"
	"top1/internal/services/sociallens"
	"top1/internal/tasks"
)

const (
	creatorDecisionEmailType = "creator_application_decision"
	creatorMetricsSource     = "sociallens"
	creatorStaleFetchAfter   = 10 * time.Minute
)

var (
	ErrCreatorReviewNotFound        = repo.ErrCreatorReviewNotFound
	ErrCreatorReviewAlreadyDecided  = repo.ErrCreatorReviewAlreadyDecided
	ErrCreatorReviewNotReady        = repo.ErrCreatorReviewNotReady
	ErrCreatorReviewDecisionInvalid = errors.New("invalid creator review decision")
)

// MetricsProvider is the social metrics source used to enrich creator reviews.
// The SocialLens client implements it; tests can substitute a fake.
type MetricsProvider interface {
	Profile(ctx context.Context, platform, username string) (*sociallens.Profile, error)
	ProfilePosts(ctx context.Context, platform, username string, limit int) (*sociallens.ProfilePosts, error)
}

type CreatorReviewService struct {
	creatorRepo *repo.CreatorRepository
	reviewRepo  *repo.CreatorReviewRepository
	authRepo    *repo.AuthRepository
	taskClient  *tasks.Client
	provider    MetricsProvider
	cfg         *config.Config
	now         func() time.Time
}

func NewCreatorReviewService(
	creatorRepo *repo.CreatorRepository,
	reviewRepo *repo.CreatorReviewRepository,
	authRepo *repo.AuthRepository,
	taskClient *tasks.Client,
	provider MetricsProvider,
	cfg *config.Config,
) *CreatorReviewService {
	return &CreatorReviewService{
		creatorRepo: creatorRepo,
		reviewRepo:  reviewRepo,
		authRepo:    authRepo,
		taskClient:  taskClient,
		provider:    provider,
		cfg:         cfg,
		now:         time.Now,
	}
}

// Enrich fetches public metrics for each social account that has not been
// fetched yet, persists per-account progress after every account, and then
// scores the review. A 402 (credits exhausted) or an unconfigured provider
// stops all calls and routes the review to manual review. Transient failures
// return an error so the task is retried and already-fetched accounts are
// skipped without spending credits twice.
func (s *CreatorReviewService) Enrich(ctx context.Context, profileID string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()

	parsedProfileID, err := uuid.Parse(profileID)
	if err != nil {
		return fmt.Errorf("invalid profile id: %w", err)
	}

	review, err := s.reviewRepo.GetActiveByProfileID(ctx, parsedProfileID)
	if err != nil {
		if errors.Is(err, repo.ErrCreatorReviewNotFound) {
			return nil
		}
		return err
	}
	if review.Status != models.CreatorReviewFetching {
		return nil
	}

	accounts, err := s.creatorRepo.ListSocialAccountsByProfileID(ctx, parsedProfileID)
	if err != nil {
		return err
	}

	signals := review.Signals
	if signals.Accounts == nil {
		signals.Accounts = map[string]models.CreatorAccountSignal{}
	}

	if len(accounts) == 0 {
		return s.finishManual(ctx, review.ID, &signals, "no social accounts to verify", nil)
	}

	if s.provider == nil || s.cfg == nil || !s.cfg.SocialLensEnabled() {
		return s.finishManual(ctx, review.ID, &signals, "social metrics provider is not configured", nil)
	}

	stopReason := ""
	for _, account := range accounts {
		key := account.ID.String()
		existing, hasExisting := signals.Accounts[key]
		if hasExisting && isTerminalAccountSignal(existing.Status) {
			continue
		}

		signal := existing
		signal.SocialAccountID = account.ID
		signal.Platform = account.Platform
		signal.Handle = account.Handle
		signal.Error = ""

		if signal.Profile == nil {
			profile, fetchErr := s.provider.Profile(ctx, account.Platform, account.Handle)
			if fetchErr != nil {
				code, message := classifyProviderError(fetchErr)
				signal.Status = models.CreatorSignalStatusError
				signal.Error = message
				signals.Accounts[key] = signal

				if code == providerStopCredits {
					stopReason = message
					break
				}
				if code == providerStopAccount {
					stopReason = message
					break
				}
				if code == providerTransient {
					_ = s.reviewRepo.SaveSignals(ctx, review.ID, &signals)
					return fetchErr
				}

				_ = s.reviewRepo.SaveSignals(ctx, review.ID, &signals)
				continue
			}

			now := s.now().UTC()
			snapshot := profileSnapshot(profile, now)
			signal.Profile = &snapshot

			switch {
			case profile.Missing():
				signal.Status = models.CreatorSignalStatusNotFound
				signal.Error = "social profile not found"
			case profile.Private:
				signal.Status = models.CreatorSignalStatusPrivate
				signal.Error = "social profile is private"
			case snapshot.Followers == nil:
				signal.Status = models.CreatorSignalStatusInsufficientData
				signal.Error = "follower count is unavailable"
			}

			if signal.Status != "" {
				signal.FetchedAt = &now
				signals.Accounts[key] = signal
				_ = s.reviewRepo.SaveSignals(ctx, review.ID, &signals)
				continue
			}
		}

		posts, fetchErr := s.provider.ProfilePosts(ctx, account.Platform, account.Handle, creatorRecentPostsLimit)
		if fetchErr != nil {
			// Keep the profile snapshot so a retry only re-requests posts.
			code, message := classifyProviderError(fetchErr)
			signal.Status = models.CreatorSignalStatusError
			signal.Error = message
			signals.Accounts[key] = signal

			if code == providerStopCredits || code == providerStopAccount {
				stopReason = message
				break
			}
			if code == providerTransient {
				_ = s.reviewRepo.SaveSignals(ctx, review.ID, &signals)
				return fetchErr
			}

			_ = s.reviewRepo.SaveSignals(ctx, review.ID, &signals)
			continue
		}

		now := s.now().UTC()
		signal.FetchedAt = &now

		switch {
		case posts.Missing():
			signal.Status = models.CreatorSignalStatusNotFound
			signal.Error = "social profile not found"
		case posts.Private != nil && *posts.Private:
			signal.Status = models.CreatorSignalStatusPrivate
			signal.Error = "social profile is private"
		default:
			recent := latestPosts(posts.Posts, creatorRecentPostsLimit)
			if len(recent) == 0 {
				signal.Status = models.CreatorSignalStatusInsufficientData
				signal.Error = "no recent public posts"
				break
			}

			var followers int64
			if signal.Profile != nil && signal.Profile.Followers != nil {
				followers = *signal.Profile.Followers
			}

			avgViews, engagement, measuredViews := computePostMetrics(recent, followers)
			if measuredViews == 0 || avgViews == nil {
				signal.Status = models.CreatorSignalStatusInsufficientData
				signal.Error = "recent posts do not expose view counts"
				signal.Posts = postSnapshots(recent)
				break
			}

			signal.Status = models.CreatorSignalStatusOK
			signal.Posts = postSnapshots(recent)
			signal.AverageViews = avgViews
			signal.EngagementRate = engagement
			signal.MeasuredPosts = measuredViews
		}

		signals.Accounts[key] = signal

		if signal.Status == models.CreatorSignalStatusOK && signal.Profile != nil && signal.Profile.Followers != nil {
			method := creatorMetricsSource
			if err := s.creatorRepo.UpdateSocialAccountMetrics(
				ctx,
				account.ID,
				signal.Profile.Followers,
				signal.AverageViews,
				signal.EngagementRate,
				creatorMetricsSource,
				now,
				&now,
				&method,
			); err != nil {
				return err
			}
		}

		_ = s.reviewRepo.SaveSignals(ctx, review.ID, &signals)
	}

	if stopReason != "" {
		return s.finishManual(ctx, review.ID, &signals, stopReason, nil)
	}

	return s.finishEnrichment(ctx, review.ID, accounts, &signals)
}

func (s *CreatorReviewService) finishEnrichment(
	ctx context.Context,
	reviewID uuid.UUID,
	accounts []models.CreatorSocialAccount,
	signals *models.CreatorReviewSignals,
) error {
	now := s.now().UTC()

	var metrics []creatorAccountMetric
	allVerified := len(accounts) > 0
	var manualReasons []string

	for _, account := range accounts {
		signal, ok := signals.Accounts[account.ID.String()]
		if !ok || signal.Status != models.CreatorSignalStatusOK || signal.Profile == nil || signal.Profile.Followers == nil || signal.AverageViews == nil {
			allVerified = false
			reason := "social account could not be verified"
			if ok {
				if signal.Error != "" {
					reason = signal.Platform + " @" + signal.Handle + ": " + signal.Error
				} else if signal.Status == models.CreatorSignalStatusInsufficientData {
					reason = signal.Platform + " @" + signal.Handle + ": insufficient metrics"
				}
			}
			manualReasons = append(manualReasons, reason)
			continue
		}

		metrics = append(metrics, creatorAccountMetric{
			Followers:      *signal.Profile.Followers,
			AverageViews:   signal.AverageViews,
			EngagementRate: signal.EngagementRate,
		})

	}

	var scorePtr *int
	var tierPtr *string

	if len(metrics) > 0 {
		score, tier, breakdown := scoreCreatorMetrics(metrics, !allVerified)
		scorePtr = &score
		tierPtr = &tier
		signals.ScoreBreakdown = &breakdown
	}

	status := models.CreatorReviewPendingReview
	var autoDecideAt *time.Time
	var lastError *string

	if allVerified {
		window := time.Duration(config.DefaultCreatorReviewAutoDecideMinutes) * time.Minute
		if s.cfg != nil && s.cfg.CreatorReviewAutoDecideMinutes > 0 {
			window = time.Duration(s.cfg.CreatorReviewAutoDecideMinutes) * time.Minute
		}
		deadline := now.Add(window)
		autoDecideAt = &deadline
	} else {
		status = models.CreatorReviewNeedsManualReview
		reason := "manual review required"
		if len(manualReasons) > 0 {
			reason = strings.Join(manualReasons, "; ")
		}
		lastError = &reason
	}

	updated, err := s.reviewRepo.CompleteEnrichment(ctx, repo.CompleteEnrichmentParams{
		ReviewID:     reviewID,
		Status:       status,
		Score:        scorePtr,
		Tier:         tierPtr,
		Signals:      signals,
		LastError:    lastError,
		FetchedAt:    now,
		AutoDecideAt: autoDecideAt,
	})
	if err != nil {
		if errors.Is(err, repo.ErrCreatorReviewNotFetching) {
			return nil
		}
		return err
	}

	tierLog := ""
	if updated.Tier != nil {
		tierLog = *updated.Tier
	}
	slog.Info("creator_review.enrichment_complete",
		"review_id", reviewID.String(),
		"status", updated.Status,
		"tier", tierLog,
		"auto_decide_at", updated.AutoDecideAt,
	)

	if status == models.CreatorReviewPendingReview && autoDecideAt != nil {
		s.scheduleAutoDecide(ctx, reviewID, *autoDecideAt)
	}

	return nil
}

func (s *CreatorReviewService) finishManual(
	ctx context.Context,
	reviewID uuid.UUID,
	signals *models.CreatorReviewSignals,
	reason string,
	score *int,
) error {
	now := s.now().UTC()
	var tier *string
	if score == nil {
		// Score partial results if any metrics were captured before stopping.
		var metrics []creatorAccountMetric
		for _, signal := range signals.Accounts {
			if signal.Profile != nil && signal.Profile.Followers != nil && signal.AverageViews != nil {
				metrics = append(metrics, creatorAccountMetric{
					Followers:      *signal.Profile.Followers,
					AverageViews:   signal.AverageViews,
					EngagementRate: signal.EngagementRate,
				})
			}
		}
		if len(metrics) > 0 {
			value, tierValue, breakdown := scoreCreatorMetrics(metrics, true)
			score = &value
			tier = &tierValue
			signals.ScoreBreakdown = &breakdown
		}
	}

	_, err := s.reviewRepo.CompleteEnrichment(ctx, repo.CompleteEnrichmentParams{
		ReviewID:  reviewID,
		Status:    models.CreatorReviewNeedsManualReview,
		Score:     score,
		Tier:      tier,
		Signals:   signals,
		LastError: &reason,
		FetchedAt: now,
	})
	if err != nil && !errors.Is(err, repo.ErrCreatorReviewNotFetching) {
		return err
	}

	slog.Warn("creator_review.manual_review_required",
		"review_id", reviewID.String(),
		"reason", reason,
	)
	return nil
}

func (s *CreatorReviewService) scheduleAutoDecide(
	ctx context.Context,
	reviewID uuid.UUID,
	at time.Time,
) {
	if s.taskClient == nil {
		return
	}

	if err := s.taskClient.EnqueueCreatorAutoDecide(ctx, reviewID.String(), at); err != nil {
		// The periodic sweeper re-enqueues overdue reviews, so a queue hiccup
		// here does not lose the deadline.
		slog.Error("creator_review.auto_decide_enqueue_failed",
			"review_id", reviewID.String(),
			"error", err,
		)
	}
}

// AutoDecide applies the deadline decision once the 6-hour window ends. It
// runs as a scheduled task and is safe to invoke repeatedly.
func (s *CreatorReviewService) AutoDecide(ctx context.Context, reviewID string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	parsedID, err := uuid.Parse(reviewID)
	if err != nil {
		return fmt.Errorf("invalid review id: %w", err)
	}

	review, err := s.reviewRepo.GetByID(ctx, parsedID)
	if err != nil {
		if errors.Is(err, repo.ErrCreatorReviewNotFound) {
			return nil
		}
		return err
	}

	if review.Status != models.CreatorReviewPendingReview {
		return nil
	}

	now := s.now().UTC()
	if review.Score == nil {
		_, flagErr := s.reviewRepo.FlagForManualReview(ctx, review.ID, "automatic decision skipped: score is unavailable")
		if flagErr != nil && !errors.Is(flagErr, repo.ErrCreatorReviewNotReady) {
			return flagErr
		}
		return nil
	}

	if review.AutoDecideAt == nil || review.AutoDecideAt.After(now) {
		// Task fired early; the sweeper picks it up again at the deadline.
		if review.AutoDecideAt != nil {
			s.scheduleAutoDecide(ctx, review.ID, *review.AutoDecideAt)
		}
		return nil
	}

	threshold := config.DefaultCreatorAutoApproveMinScore
	if s.cfg != nil && s.cfg.CreatorAutoApproveMinScore > 0 {
		threshold = s.cfg.CreatorAutoApproveMinScore
	}

	decision := models.CreatorReviewRejected
	reason := fmt.Sprintf("Automatic decision: score %d is below the minimum score of %d", *review.Score, threshold)
	if *review.Score >= threshold {
		decision = models.CreatorReviewApproved
		reason = fmt.Sprintf("Automatic decision: score %d meets the minimum score of %d", *review.Score, threshold)
	}

	updated, err := s.reviewRepo.DecideAutomatically(ctx, review.ID, decision, reason)
	if err != nil {
		if errors.Is(err, repo.ErrCreatorReviewAlreadyDecided) ||
			errors.Is(err, repo.ErrCreatorReviewNotDue) ||
			errors.Is(err, repo.ErrCreatorReviewNotReady) {
			return nil
		}
		return err
	}

	slog.Info("creator_review.auto_decided",
		"review_id", updated.ID.String(),
		"decision", updated.Status,
		"score", *review.Score,
	)

	s.sendDecisionEmail(ctx, updated, &reason)
	return nil
}

// List returns the admin review queue.
func (s *CreatorReviewService) List(
	ctx context.Context,
	status *string,
	limit int,
	offset int,
) (*models.CreatorReviewList, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	if status != nil && *status != "" {
		if !isValidReviewStatus(*status) {
			return nil, ErrCreatorReviewDecisionInvalid
		}
	} else {
		status = nil
	}

	reviews, err := s.reviewRepo.List(ctx, status, limit, offset)
	if err != nil {
		return nil, err
	}

	return &models.CreatorReviewList{
		Reviews: reviews,
		Limit:   limit,
		Offset:  offset,
	}, nil
}

// GetDetail returns a review with its profile summary and social accounts.
func (s *CreatorReviewService) GetDetail(
	ctx context.Context,
	reviewID string,
) (*models.CreatorReviewDetail, error) {
	parsedID, err := uuid.Parse(reviewID)
	if err != nil {
		return nil, repo.ErrCreatorReviewNotFound
	}

	return s.reviewRepo.GetDetail(ctx, parsedID)
}

func (s *CreatorReviewService) Approve(
	ctx context.Context,
	reviewID string,
	adminID string,
	reason *string,
) (*models.CreatorReview, error) {
	return s.decideHuman(ctx, reviewID, adminID, models.CreatorReviewApproved, reason)
}

func (s *CreatorReviewService) Reject(
	ctx context.Context,
	reviewID string,
	adminID string,
	reason string,
) (*models.CreatorReview, error) {
	trimmed := strings.TrimSpace(reason)
	if trimmed == "" {
		return nil, ErrCreatorReviewDecisionInvalid
	}
	return s.decideHuman(ctx, reviewID, adminID, models.CreatorReviewRejected, &trimmed)
}

func (s *CreatorReviewService) decideHuman(
	ctx context.Context,
	reviewID string,
	adminID string,
	decision string,
	reason *string,
) (*models.CreatorReview, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	parsedReviewID, err := uuid.Parse(reviewID)
	if err != nil {
		return nil, repo.ErrCreatorReviewNotFound
	}
	parsedAdminID, err := uuid.Parse(adminID)
	if err != nil {
		return nil, fmt.Errorf("invalid admin id: %w", err)
	}

	var normalizedReason *string
	if reason != nil {
		trimmed := strings.TrimSpace(*reason)
		if trimmed != "" {
			normalizedReason = &trimmed
		}
	}
	if decision == models.CreatorReviewApproved && normalizedReason == nil {
		defaultReason := "Approved by review team"
		normalizedReason = &defaultReason
	}

	updated, err := s.reviewRepo.DecideByHuman(ctx, parsedReviewID, decision, parsedAdminID, normalizedReason)
	if err != nil {
		return nil, err
	}

	slog.Info("creator_review.human_decided",
		"review_id", updated.ID.String(),
		"decision", updated.Status,
		"admin_id", adminID,
	)

	s.sendDecisionEmail(ctx, updated, normalizedReason)
	return updated, nil
}

func (s *CreatorReviewService) sendDecisionEmail(
	ctx context.Context,
	review *models.CreatorReview,
	reason *string,
) {
	if s.taskClient == nil || s.authRepo == nil {
		return
	}

	user, err := s.authRepo.GetUserByID(ctx, review.UserID.String())
	if err != nil {
		slog.Error("creator_review.decision_email_user_lookup_failed",
			"review_id", review.ID.String(),
			"user_id", review.UserID.String(),
			"error", err,
		)
		return
	}

	displayName := ""
	detail, err := s.reviewRepo.GetDetail(ctx, review.ID)
	if err == nil && detail != nil {
		displayName = detail.Profile.DisplayName
	}

	appURL := ""
	if s.cfg != nil {
		appURL = strings.TrimRight(s.cfg.AppUrl, "/")
	}

	referenceID := review.ID.String()
	if detail != nil {
		referenceID = detail.Profile.ID.String()
	}

	data := mail.CreatorApplicationDecisionEmailData{
		FirstName:    user.FirstName,
		DisplayName:  displayName,
		DashboardURL: appURL,
		ReferenceID:  referenceID,
	}

	var (
		body    string
		subject string
		taskID  string
	)

	switch review.Status {
	case models.CreatorReviewApproved:
		body, err = mail.RenderCreatorApplicationApprovedEmail(data)
		subject = "You're approved on Top1"
		taskID = "creator-review-approved:" + review.ID.String()
	case models.CreatorReviewRejected:
		if reason != nil {
			data.Reason = *reason
		}
		body, err = mail.RenderCreatorApplicationRejectedEmail(data)
		subject = "Update on your Top1 creator application"
		taskID = "creator-review-rejected:" + review.ID.String()
	default:
		return
	}

	if err != nil {
		slog.Error("creator_review.decision_email_render_failed",
			"review_id", review.ID.String(),
			"decision", review.Status,
			"error", err,
		)
		return
	}

	if _, err := s.taskClient.SendEmail(
		ctx,
		taskID,
		creatorDecisionEmailType,
		user.Email,
		subject,
		body,
		true,
	); err != nil {
		// The decision is already persisted; a missing email is logged and the
		// admin can still see the outcome in the queue.
		slog.Error("creator_review.decision_email_enqueue_failed",
			"review_id", review.ID.String(),
			"decision", review.Status,
			"error", err,
		)
	}
}

// Sweep enqueues due auto-decisions and re-enqueues stale enrichment jobs so
// a dropped queue task cannot strand a review indefinitely.
func (s *CreatorReviewService) Sweep(ctx context.Context) {
	if s.taskClient == nil {
		return
	}

	overdue, err := s.reviewRepo.ListOverdue(ctx, 100)
	if err != nil {
		slog.Error("creator_review.sweep_overdue_failed", "error", err)
	} else {
		for _, review := range overdue {
			at := s.now().UTC()
			if err := s.taskClient.EnqueueCreatorAutoDecide(ctx, review.ID.String(), at); err != nil {
				slog.Error("creator_review.sweep_auto_decide_enqueue_failed",
					"review_id", review.ID.String(),
					"error", err,
				)
			}
		}
	}

	stale, err := s.reviewRepo.ListStaleFetching(ctx, creatorStaleFetchAfter, 100)
	if err != nil {
		slog.Error("creator_review.sweep_stale_failed", "error", err)
		return
	}
	for _, review := range stale {
		if err := s.taskClient.EnqueueCreatorEnrich(ctx, review.ProfileID.String()); err != nil {
			slog.Error("creator_review.sweep_enrich_enqueue_failed",
				"profile_id", review.ProfileID.String(),
				"error", err,
			)
		}
	}
}

type providerErrorClass int

const (
	providerNonTransient providerErrorClass = iota
	providerTransient
	providerStopCredits
	providerStopAccount
)

func classifyProviderError(err error) (providerErrorClass, string) {
	message := err.Error()
	switch {
	case errors.Is(err, sociallens.ErrFreeTierExhausted):
		return providerStopCredits, "social metrics credits exhausted"
	case errors.Is(err, sociallens.ErrNotConfigured):
		return providerStopAccount, "social metrics provider is not configured"
	case errors.Is(err, sociallens.ErrInvalidKey):
		return providerStopAccount, "social metrics provider key was rejected"
	case errors.Is(err, sociallens.ErrEmailNotVerified):
		return providerStopAccount, "social metrics provider account email is not verified"
	case sociallens.IsTransient(err):
		return providerTransient, message
	default:
		return providerNonTransient, message
	}
}

func isTerminalAccountSignal(status string) bool {
	switch status {
	case models.CreatorSignalStatusOK,
		models.CreatorSignalStatusNotFound,
		models.CreatorSignalStatusPrivate,
		models.CreatorSignalStatusInsufficientData:
		return true
	default:
		return false
	}
}

func profileSnapshot(profile *sociallens.Profile, fetchedAt time.Time) models.CreatorAccountProfileSnapshot {
	snapshot := models.CreatorAccountProfileSnapshot{
		Username:   profile.Username,
		Platform:   profile.Platform,
		Verified:   profile.Verified,
		Private:    profile.Private,
		Videos:     profile.Videos,
		PlatformID: profile.ID,
		FetchedAt:  &fetchedAt,
	}

	if profile.Exists != nil && !*profile.Exists {
		return snapshot
	}

	followers := profile.Followers
	if followers == nil {
		followers = profile.FollowersRounded
	}
	snapshot.Followers = followers
	exact := profile.Followers != nil
	if profile.IsExact != nil {
		exact = *profile.IsExact && profile.Followers != nil
	}
	snapshot.FollowersExact = &exact

	return snapshot
}

func postSnapshots(posts []sociallens.Post) []models.CreatorPostSnapshot {
	snapshots := make([]models.CreatorPostSnapshot, 0, len(posts))
	for _, post := range posts {
		snapshots = append(snapshots, models.CreatorPostSnapshot{
			ID:          post.ID,
			URL:         post.URL,
			PublishedAt: parseProviderTime(post.PublishedAt),
			Views:       post.Views,
			Likes:       post.Likes,
			Comments:    post.Comments,
			Shares:      post.Shares,
			LikesHidden: post.LikesHidden,
		})
	}
	return snapshots
}

func isValidReviewStatus(status string) bool {
	switch status {
	case models.CreatorReviewFetching,
		models.CreatorReviewPendingReview,
		models.CreatorReviewNeedsManualReview,
		models.CreatorReviewApproved,
		models.CreatorReviewRejected:
		return true
	default:
		return false
	}
}
