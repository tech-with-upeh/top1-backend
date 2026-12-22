package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
	"uuid"

	"top1/internal/config"
	"top1/internal/models"
	"top1/internal/repo"
	"top1/internal/services/didit"
	"top1/internal/services/mail"
	"top1/internal/tasks"
	"top1/internal/utils"
)

const (
	representativeVerificationSessionTTL = 7 * 24 * time.Hour
	representativeVerificationEmailType  = "representative_verification"
	businessVerificationSessionTTL       = 7 * 24 * time.Hour
	businessVerificationEmailType        = "business_verification"
)

var (
	ErrVerificationUnavailable       = errors.New("identity verification is unavailable")
	ErrConsentRequired               = errors.New("consent is required before verification")
	ErrAlreadyRepresentativeVerified = errors.New("business is already representative verified")
	ErrRoleNotEligible               = errors.New("member role cannot represent the business")
	ErrVerificationNotFound          = errors.New("representative verification not found")
	ErrAlreadyBusinessVerified       = errors.New("business is already legally verified")
	ErrTier2Required                 = errors.New("tier 2 verification is required first")
	ErrBusinessRoleNotEligible       = errors.New("member role cannot verify the business")
	ErrBusinessVerificationNotFound  = errors.New("business verification not found")
	ErrInvalidWebhookSignature       = errors.New("invalid webhook signature")
	ErrStaleWebhook                  = errors.New("stale webhook")
	ErrInvalidWebhookPayload         = errors.New("invalid webhook payload")
	ErrWebhookNotConfigured          = errors.New("webhook signing secret is not configured")
)

type VerificationService struct {
	didit         *didit.Client
	verifications *repo.VerificationRepository
	businesses    *repo.BusinessRepository
	members       *repo.MemberRepository
	authRepo      *repo.AuthRepository
	taskClient    *tasks.Client
	cfg           *config.Config
}

func NewVerificationService(
	diditClient *didit.Client,
	verifications *repo.VerificationRepository,
	businesses *repo.BusinessRepository,
	members *repo.MemberRepository,
	authRepo *repo.AuthRepository,
	taskClient *tasks.Client,
	cfg *config.Config,
) *VerificationService {
	return &VerificationService{
		didit:         diditClient,
		verifications: verifications,
		businesses:    businesses,
		members:       members,
		authRepo:      authRepo,
		taskClient:    taskClient,
		cfg:           cfg,
	}
}

// StartRepresentativeVerification creates (or reuses) a Didit hosted session
// for a member whose role is allowed to represent the business. Consent must
// be explicitly given; it is stored before the provider is called.
func (s *VerificationService) StartRepresentativeVerification(
	ctx context.Context,
	userID string,
	businessID string,
	consent bool,
) (*models.RepresentativeVerificationStart, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	if !s.cfg.DiditEnabled() {
		return nil, ErrVerificationUnavailable
	}

	if !consent {
		return nil, ErrConsentRequired
	}

	business, err := s.businesses.GetByID(ctx, userID, businessID)
	if err != nil {
		return nil, err
	}

	if business.VerificationTier >= models.BusinessTierRepresentativeVerified {
		return nil, ErrAlreadyRepresentativeVerified
	}

	if !models.CanRepresentBusiness(business.MemberRole) {
		return nil, ErrRoleNotEligible
	}

	userUUID, err := parseUserUUID(userID)
	if err != nil {
		return nil, err
	}

	// A live session for this business is reused instead of paying for a
	// second one, provided its hosted URL has not aged out.
	live, err := s.verifications.GetLiveByProfileID(ctx, business.ID)
	if err == nil {
		expires := live.CreatedAt.Add(representativeVerificationSessionTTL)
		fresh := time.Now().Before(expires)

		if fresh && live.SessionURL != nil && *live.SessionURL != "" {
			return &models.RepresentativeVerificationStart{
				SessionID:    valueOrEmpty(live.ProviderSessionID),
				URL:          *live.SessionURL,
				ExpiresAt:    &expires,
				Reused:       true,
				Status:       live.Status,
				Verification: mapAPI(live),
			}, nil
		}

		live.Status = models.RepresentativeVerificationExpired
		if updateErr := s.verifications.Update(ctx, live); updateErr != nil {
			slog.Error("representative_verification.expire_stale_session_failed",
				"profile_id", business.ID.String(),
				"error", updateErr,
			)
		}
	} else if !errors.Is(err, repo.ErrRepresentativeVerificationNotFound) {
		return nil, err
	}

	// One KYC per user: an approved identity verification covers every
	// business the same person is authorized to represent.
	approved, err := s.verifications.GetApprovedByUserID(ctx, userUUID)
	if err == nil {
		reused, reuseErr := s.verifications.CreateReusedApproval(
			ctx,
			business.ID,
			userUUID,
			approved.Summary,
		)
		if reuseErr != nil {
			return nil, reuseErr
		}

		if err := s.verifications.SetBusinessRepresentativeVerified(
			ctx,
			business.ID,
			userUUID,
			&business.MemberRole,
			summaryExpiry(reused.Summary),
		); err != nil {
			return nil, err
		}

		s.sendApprovedEmail(ctx, reused, business.DisplayName)

		return &models.RepresentativeVerificationStart{
			Reused:       true,
			Status:       models.RepresentativeVerificationApproved,
			Verification: mapAPI(reused),
		}, nil
	} else if !errors.Is(err, repo.ErrRepresentativeVerificationNotFound) {
		return nil, err
	}

	callback := strings.TrimRight(s.cfg.AppUrl, "/") +
		"/business/" + business.ID.String() + "/verification?status=done"

	session, err := s.didit.CreateSession(ctx, didit.CreateSessionInput{
		WorkflowID: s.cfg.DiditWorkflowID,
		VendorData: userID,
		Callback:   callback,
		Metadata: map[string]any{
			"business_profile_id": business.ID.String(),
			"tier":                2,
		},
	})
	if err != nil {
		slog.Error("representative_verification.session_create_failed",
			"user_id", userID,
			"profile_id", business.ID.String(),
			"error", err,
		)
		return nil, fmt.Errorf("create verification session: %w", err)
	}

	stored, err := s.verifications.CreateSession(
		ctx,
		business.ID,
		userUUID,
		session.SessionID,
		session.URL,
	)
	if err != nil {
		return nil, err
	}

	expires := stored.CreatedAt.Add(representativeVerificationSessionTTL)

	return &models.RepresentativeVerificationStart{
		SessionID: session.SessionID,
		URL:       session.URL,
		ExpiresAt: &expires,
		Status:    stored.Status,
	}, nil
}

func (s *VerificationService) GetRepresentativeVerification(
	ctx context.Context,
	userID string,
	businessID string,
) (*models.RepresentativeVerification, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	business, err := s.businesses.GetByID(ctx, userID, businessID)
	if err != nil {
		return nil, err
	}

	session, err := s.verifications.GetLatestByProfileID(ctx, business.ID)
	if err != nil {
		return nil, translateVerificationError(err)
	}

	return mapAPI(session), nil
}

// RefreshRepresentativeVerification reconciles a session against Didit directly. It
// runs the same transition logic as the webhook, and is the fallback when a
// delivery is missed.
func (s *VerificationService) RefreshRepresentativeVerification(
	ctx context.Context,
	userID string,
	businessID string,
) (*models.RepresentativeVerification, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	if !s.cfg.DiditEnabled() {
		return nil, ErrVerificationUnavailable
	}

	business, err := s.businesses.GetByID(ctx, userID, businessID)
	if err != nil {
		return nil, err
	}

	session, err := s.verifications.GetLatestByProfileID(ctx, business.ID)
	if err != nil {
		return nil, translateVerificationError(err)
	}

	if session.ProviderSessionID == nil || *session.ProviderSessionID == "" {
		// Reused approval: nothing to reconcile.
		return mapAPI(session), nil
	}

	decision, err := s.didit.GetDecision(ctx, *session.ProviderSessionID)
	if err != nil {
		return nil, err
	}

	if err := s.applyDecision(
		ctx,
		session,
		decision.Status,
		nil,
		decision.Checks(),
	); err != nil {
		return nil, err
	}

	updated, err := s.verifications.GetLatestByProfileID(ctx, business.ID)
	if err != nil {
		return nil, err
	}

	return mapAPI(updated), nil
}

type diditResubmitInfo struct {
	NodesToResubmit []string          `json:"nodes_to_resubmit"`
	Reasons         map[string]string `json:"reasons"`
}

type diditWebhookEvent struct {
	EventID     string             `json:"event_id"`
	WebhookType string             `json:"webhook_type"`
	Timestamp   json.Number        `json:"timestamp"`
	SessionID   string             `json:"session_id"`
	Status      string             `json:"status"`
	VendorData  string             `json:"vendor_data"`
	Metadata    map[string]any     `json:"metadata"`
	Decision    json.RawMessage    `json:"decision"`
	Resubmit    *diditResubmitInfo `json:"resubmit_info"`
}

// HandleDiditWebhook authenticates and applies one signed delivery. It returns
// the recorded outcome so callers can log it.
func (s *VerificationService) HandleDiditWebhook(
	ctx context.Context,
	raw []byte,
	signature string,
) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if !s.cfg.DiditWebhookEnabled() {
		return "", ErrWebhookNotConfigured
	}

	canonical, err := utils.CanonicalJSON(raw)
	if err != nil {
		return "", ErrInvalidWebhookPayload
	}

	if !utils.VerifyDiditSignature(s.cfg.DiditWebhookSecret, canonical, signature) {
		return "", ErrInvalidWebhookSignature
	}

	var event diditWebhookEvent
	if err := json.Unmarshal(raw, &event); err != nil {
		return "", ErrInvalidWebhookPayload
	}

	timestamp, err := strconv.ParseInt(string(event.Timestamp), 10, 64)
	if err != nil {
		return "", ErrInvalidWebhookPayload
	}

	if err := utils.WebhookTimestampIsFresh(timestamp, time.Now().Unix()); err != nil {
		return "", ErrStaleWebhook
	}

	if event.EventID == "" {
		return "", ErrInvalidWebhookPayload
	}

	sessionID := event.SessionID
	status := event.Status

	var sessionIDPtr *string
	if sessionID != "" {
		sessionIDPtr = &sessionID
	}

	recorded, err := s.verifications.RecordWebhookEvent(
		ctx,
		event.EventID,
		event.WebhookType,
		sessionIDPtr,
		&status,
		raw,
	)
	if err != nil {
		return "", err
	}

	if !recorded {
		return "duplicate", nil
	}

	finish := func(outcome string) (string, error) {
		if err := s.verifications.FinishWebhookEvent(ctx, event.EventID, outcome); err != nil {
			slog.Error("representative_verification.webhook_finish_failed",
				"event_id", event.EventID,
				"error", err,
			)
		}
		return outcome, nil
	}

	target, err := s.resolveWebhookTarget(ctx, event)
	if err != nil {
		if errors.Is(err, repo.ErrRepresentativeVerificationNotFound) ||
			errors.Is(err, repo.ErrBusinessVerificationNotFound) {
			return finish("unknown_session")
		}
		return "", err
	}

	if _, known := mapDiditStatus(event.Status); !known {
		slog.Info("verification.webhook_status_ignored",
			"event_id", event.EventID,
			"status", event.Status,
			"tier", target.tier,
		)
		return finish("ignored_status")
	}

	var decision *didit.Decision
	if len(event.Decision) > 0 && string(event.Decision) != "null" {
		var parsed didit.Decision
		if err := json.Unmarshal(event.Decision, &parsed); err == nil {
			decision = &parsed
		}
	}

	if target.representative != nil {
		if err := s.applyDecision(ctx, target.representative, event.Status, event.Resubmit, decision); err != nil {
			return "", err
		}
		return finish("processed")
	}

	if err := s.applyBusinessDecision(ctx, target.business, event.Status, event.Resubmit, decision); err != nil {
		return "", err
	}

	return finish("processed")
}

// webhookTarget is the local attempt a delivery belongs to. Exactly one of
// representative/business is set.
type webhookTarget struct {
	tier           int
	representative *models.RepresentativeVerificationSession
	business       *models.BusinessVerificationSession
}

// resolveWebhookTarget finds the attempt a delivery refers to. The provider
// session id is authoritative and is looked up in both tier tables. When the
// delivery omits it, metadata.business_profile_id + metadata.tier select the
// table and the latest attempt, and vendor_data (the authenticated user) must
// match that attempt's initiator so a stale or forged event cannot touch
// another user's attempt.
func (s *VerificationService) resolveWebhookTarget(
	ctx context.Context,
	event diditWebhookEvent,
) (*webhookTarget, error) {
	if event.SessionID != "" {
		session, err := s.verifications.GetByProviderID(ctx, event.SessionID)
		if err == nil {
			return &webhookTarget{tier: 2, representative: session}, nil
		}
		if !errors.Is(err, repo.ErrRepresentativeVerificationNotFound) {
			return nil, err
		}

		businessSession, err := s.verifications.GetBusinessByProviderID(ctx, event.SessionID)
		if err == nil {
			return &webhookTarget{tier: 3, business: businessSession}, nil
		}
		if !errors.Is(err, repo.ErrBusinessVerificationNotFound) {
			return nil, err
		}
	}

	rawProfileID, ok := event.Metadata["business_profile_id"].(string)
	if !ok || strings.TrimSpace(rawProfileID) == "" {
		return nil, repo.ErrRepresentativeVerificationNotFound
	}

	profileID, err := uuid.Parse(rawProfileID)
	if err != nil {
		return nil, repo.ErrRepresentativeVerificationNotFound
	}

	if webhookTier(event.Metadata) == 3 {
		businessSession, err := s.verifications.GetLatestBusinessByProfileID(ctx, profileID)
		if err != nil {
			return nil, err
		}
		if event.VendorData != "" && event.VendorData != businessSession.UserID.String() {
			return nil, repo.ErrBusinessVerificationNotFound
		}
		return &webhookTarget{tier: 3, business: businessSession}, nil
	}

	session, err := s.verifications.GetLatestByProfileID(ctx, profileID)
	if err != nil {
		return nil, err
	}
	if event.VendorData != "" && event.VendorData != session.UserID.String() {
		return nil, repo.ErrRepresentativeVerificationNotFound
	}

	return &webhookTarget{tier: 2, representative: session}, nil
}

func webhookTier(metadata map[string]any) int {
	if metadata == nil {
		return 0
	}

	switch value := metadata["tier"].(type) {
	case float64:
		return int(value)
	case int:
		return value
	case json.Number:
		parsed, _ := value.Int64()
		return int(parsed)
	case string:
		parsed, _ := strconv.Atoi(strings.TrimSpace(value))
		return parsed
	default:
		return 0
	}
}

// applyDecision maps a Didit status onto our state, persists it, upgrades the
// tier when approved, and queues the matching email.
func (s *VerificationService) applyDecision(
	ctx context.Context,
	session *models.RepresentativeVerificationSession,
	statusLiteral string,
	resubmit *diditResubmitInfo,
	decision *didit.Decision,
) error {
	internal, known := mapDiditStatus(statusLiteral)
	if !known {
		return nil
	}

	// Approval is terminal for this version: late or out-of-order deliveries
	// (In Progress, In Review, Kyc Expired, ...) must not regress the state or
	// revoke a verified tier.
	if isRegression(session.Status, internal) {
		slog.Info("representative_verification.ignored_after_approval",
			"profile_id", session.ProfileID.String(),
			"status", internal,
		)
		return nil
	}

	previous := session.Status
	session.Status = internal

	if decision != nil {
		session.Summary = buildSummary(decision)
		raw, err := json.Marshal(decision)
		if err != nil {
			return err
		}
		session.Decision = raw
	}

	if resubmit != nil {
		session.FailureReason = resubmitReason(resubmit)
	}

	switch internal {
	case models.RepresentativeVerificationApproved:
		now := time.Now()
		if session.DecidedAt == nil {
			session.DecidedAt = &now
		}
	case models.RepresentativeVerificationDeclined,
		models.RepresentativeVerificationExpired,
		models.RepresentativeVerificationKYCExpired:
		now := time.Now()
		if session.DecidedAt == nil {
			session.DecidedAt = &now
		}
		if internal == models.RepresentativeVerificationDeclined && session.FailureReason == nil {
			reason := declineReason(decision)
			session.FailureReason = &reason
		}
	}

	if err := s.verifications.Update(ctx, session); err != nil {
		return err
	}

	if internal == models.RepresentativeVerificationApproved {
		var expires *time.Time
		if decision != nil {
			expires = documentExpiry(decision)
		}

		role, roleErr := s.members.GetRole(ctx, session.ProfileID, session.UserID)
		if roleErr != nil && !errors.Is(roleErr, repo.ErrBusinessMemberNotFound) {
			return roleErr
		}
		var rolePtr *string
		if roleErr == nil {
			rolePtr = &role
		}

		if err := s.verifications.SetBusinessRepresentativeVerified(
			ctx,
			session.ProfileID,
			session.UserID,
			rolePtr,
			expires,
		); err != nil {
			return err
		}
	}

	if internal == previous {
		// Nothing changed beyond last_event_at; skip duplicate emails.
		return nil
	}

	businessName := s.businessName(ctx, session)
	businessURL := s.businessURL(session.ProfileID.String())

	switch internal {
	case models.RepresentativeVerificationApproved:
		s.sendApprovedEmail(ctx, session, businessName)
	case models.RepresentativeVerificationDeclined:
		s.sendDeclinedEmail(ctx, session, businessName, businessURL)
	case models.RepresentativeVerificationResubmitted:
		s.sendResubmittedEmail(ctx, session, businessName, businessURL)
	}

	slog.Info("representative_verification.status_applied",
		"profile_id", session.ProfileID.String(),
		"status", internal,
		"previous", previous,
	)

	return nil
}

// isRegression reports whether a provider update would move an approved
// attempt back to a non-approved state.
func isRegression(current string, next string) bool {
	return current == models.RepresentativeVerificationApproved &&
		next != models.RepresentativeVerificationApproved
}

func mapDiditStatus(status string) (string, bool) {
	switch status {
	case "Not Started":
		return models.RepresentativeVerificationCreated, true
	case "In Progress":
		return models.RepresentativeVerificationInProgress, true
	case "Awaiting User":
		return models.RepresentativeVerificationAwaitingUser, true
	case "In Review":
		return models.RepresentativeVerificationInReview, true
	case "Approved":
		return models.RepresentativeVerificationApproved, true
	case "Declined":
		return models.RepresentativeVerificationDeclined, true
	case "Resubmitted":
		return models.RepresentativeVerificationResubmitted, true
	case "Abandoned":
		return models.RepresentativeVerificationAbandoned, true
	case "Expired":
		return models.RepresentativeVerificationExpired, true
	case "Kyc Expired":
		return models.RepresentativeVerificationKYCExpired, true
	default:
		return "", false
	}
}

func buildSummary(decision *didit.Decision) *models.RepresentativeVerificationSummary {
	summary := &models.RepresentativeVerificationSummary{}

	if len(decision.IDVerifications) > 0 {
		id := decision.IDVerifications[0]
		summary.FullName = strings.TrimSpace(id.FirstName + " " + id.LastName)
		if summary.FullName == "" {
			summary.FullName = strings.TrimSpace(id.FullName)
		}
		summary.DateOfBirth = id.DateOfBirth
		summary.Nationality = id.Nationality
		summary.DocumentType = id.DocumentType
		summary.DocumentCountry = id.IssuingState
		summary.DocumentLast4 = utils.MaskDocumentNumber(id.DocumentNumber)
		summary.DocumentExpiry = id.ExpirationDate
	}

	if len(decision.LivenessChecks) > 0 {
		check := decision.LivenessChecks[0]
		summary.LivenessStatus = check.Status
		summary.LivenessScore = check.Score
	}

	if len(decision.FaceMatches) > 0 {
		match := decision.FaceMatches[0]
		summary.FaceMatchStatus = match.Status
		summary.FaceMatchScore = match.Score
	}

	return summary
}

func declineReason(decision *didit.Decision) string {
	if decision == nil {
		return "The verification could not be completed."
	}

	if len(decision.Reviews) > 0 {
		for index := len(decision.Reviews) - 1; index >= 0; index-- {
			if comment := strings.TrimSpace(decision.Reviews[index].Comment); comment != "" {
				return comment
			}
		}
	}

	for _, id := range decision.IDVerifications {
		if len(id.Warnings) > 0 {
			return id.Warnings[0]
		}
	}

	for _, check := range decision.LivenessChecks {
		if len(check.Warnings) > 0 {
			return check.Warnings[0]
		}
	}

	for _, check := range decision.RegistryChecks {
		for _, warning := range check.Warnings {
			if text := warningText(warning); text != "" {
				return text
			}
		}
	}

	return "The verification could not be completed."
}

// warningText extracts a human-readable message from a Didit warning, which
// may be a plain string or an object carrying a message/code.
func warningText(raw json.RawMessage) string {
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return strings.TrimSpace(text)
	}

	var object map[string]any
	if err := json.Unmarshal(raw, &object); err != nil {
		return ""
	}

	for _, key := range []string{"message", "description", "title", "code"} {
		if value, ok := object[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}

	return ""
}

func resubmitReason(info *diditResubmitInfo) *string {
	if info == nil {
		return nil
	}

	reasons := make([]string, 0, len(info.Reasons))
	for _, reason := range info.Reasons {
		reason = strings.TrimSpace(reason)
		if reason != "" {
			reasons = append(reasons, reason)
		}
	}

	if len(reasons) == 0 {
		return nil
	}

	reason := strings.Join(reasons, " ")
	return &reason
}

func documentExpiry(decision *didit.Decision) *time.Time {
	if len(decision.IDVerifications) == 0 {
		return nil
	}

	raw := strings.TrimSpace(decision.IDVerifications[0].ExpirationDate)
	if raw == "" {
		return nil
	}

	for _, layout := range []string{"2006-01-02", "02/01/2006", "2006/01/02"} {
		if parsed, err := time.Parse(layout, raw); err == nil {
			return &parsed
		}
	}

	return nil
}

func mapAPI(session *models.RepresentativeVerificationSession) *models.RepresentativeVerification {
	return &models.RepresentativeVerification{
		ID:             session.ID,
		ProfileID:      session.ProfileID,
		Provider:       session.Provider,
		Status:         session.Status,
		Summary:        session.Summary,
		FailureReason:  session.FailureReason,
		ConsentGivenAt: session.ConsentGivenAt,
		SubmittedAt:    session.SubmittedAt,
		DecidedAt:      session.DecidedAt,
		CreatedAt:      session.CreatedAt,
		UpdatedAt:      session.UpdatedAt,
	}
}

func (s *VerificationService) businessName(
	ctx context.Context,
	session *models.RepresentativeVerificationSession,
) string {
	business, err := s.businesses.GetByID(
		ctx,
		session.UserID.String(),
		session.ProfileID.String(),
	)
	if err != nil {
		return "your business"
	}

	return business.DisplayName
}

func (s *VerificationService) businessURL(businessID string) string {
	return strings.TrimRight(s.cfg.AppUrl, "/") + "/business/" + businessID
}

func (s *VerificationService) sendApprovedEmail(
	ctx context.Context,
	session *models.RepresentativeVerificationSession,
	businessName string,
) {
	user, err := s.authRepo.GetUserByID(ctx, session.UserID.String())
	if err != nil {
		slog.Error("representative_verification.email_user_lookup_failed",
			"user_id", session.UserID.String(),
			"error", err,
		)
		return
	}

	body, err := mail.RenderRepresentativeVerificationApprovedEmail(
		mail.RepresentativeVerificationEmailData{
			FirstName:    user.FirstName,
			DisplayName:  businessName,
			DashboardURL: s.businessURL(session.ProfileID.String()),
		},
	)
	if err != nil {
		slog.Error("representative_verification.approved_email_render_failed", "error", err)
		return
	}

	if _, err := s.taskClient.SendEmail(
		ctx,
		"representative-verification-approved:"+session.ID.String(),
		representativeVerificationEmailType,
		user.Email,
		"You're verified as a business representative on Top1",
		body,
		true,
	); err != nil {
		slog.Error("representative_verification.approved_email_enqueue_failed",
			"user_id", session.UserID.String(),
			"error", err,
		)
	}
}

func (s *VerificationService) sendDeclinedEmail(
	ctx context.Context,
	session *models.RepresentativeVerificationSession,
	businessName string,
	businessURL string,
) {
	user, err := s.authRepo.GetUserByID(ctx, session.UserID.String())
	if err != nil {
		slog.Error("representative_verification.email_user_lookup_failed",
			"user_id", session.UserID.String(),
			"error", err,
		)
		return
	}

	reason := "The identity check did not pass."
	if session.FailureReason != nil && strings.TrimSpace(*session.FailureReason) != "" {
		reason = *session.FailureReason
	}

	body, err := mail.RenderRepresentativeVerificationDeclinedEmail(
		mail.RepresentativeVerificationEmailData{
			FirstName:    user.FirstName,
			DisplayName:  businessName,
			DashboardURL: businessURL,
			Reason:       reason,
		},
	)
	if err != nil {
		slog.Error("representative_verification.declined_email_render_failed", "error", err)
		return
	}

	if _, err := s.taskClient.SendEmail(
		ctx,
		"representative-verification-declined:"+session.ID.String(),
		representativeVerificationEmailType,
		user.Email,
		"Your Top1 identity check needs another try",
		body,
		true,
	); err != nil {
		slog.Error("representative_verification.declined_email_enqueue_failed",
			"user_id", session.UserID.String(),
			"error", err,
		)
	}
}

func (s *VerificationService) sendResubmittedEmail(
	ctx context.Context,
	session *models.RepresentativeVerificationSession,
	businessName string,
	businessURL string,
) {
	user, err := s.authRepo.GetUserByID(ctx, session.UserID.String())
	if err != nil {
		slog.Error("representative_verification.email_user_lookup_failed",
			"user_id", session.UserID.String(),
			"error", err,
		)
		return
	}

	reason := "The reviewer asked for one more attempt."
	if session.FailureReason != nil && strings.TrimSpace(*session.FailureReason) != "" {
		reason = *session.FailureReason
	}

	body, err := mail.RenderRepresentativeVerificationResubmittedEmail(
		mail.RepresentativeVerificationEmailData{
			FirstName:    user.FirstName,
			DisplayName:  businessName,
			DashboardURL: businessURL,
			Reason:       reason,
		},
	)
	if err != nil {
		slog.Error("representative_verification.resubmitted_email_render_failed", "error", err)
		return
	}

	if _, err := s.taskClient.SendEmail(
		ctx,
		"representative-verification-resubmitted:"+session.ID.String(),
		representativeVerificationEmailType,
		user.Email,
		"Action needed: retry your Top1 identity check",
		body,
		true,
	); err != nil {
		slog.Error("representative_verification.resubmitted_email_enqueue_failed",
			"user_id", session.UserID.String(),
			"error", err,
		)
	}
}

func parseUserUUID(userID string) (uuid.UUID, error) {
	parsed, err := uuid.Parse(userID)
	if err != nil {
		return uuid.UUID{}, fmt.Errorf("invalid user id: %w", err)
	}

	return parsed, nil
}

// translateVerificationError keeps repository sentinels out of the handler
// layer so GET /verifications/representative answers 404 rather than 500.
func translateVerificationError(err error) error {
	if errors.Is(err, repo.ErrRepresentativeVerificationNotFound) {
		return ErrVerificationNotFound
	}
	if errors.Is(err, repo.ErrBusinessVerificationNotFound) {
		return ErrBusinessVerificationNotFound
	}

	return err
}

func summaryExpiry(summary *models.RepresentativeVerificationSummary) *time.Time {
	if summary == nil || summary.DocumentExpiry == "" {
		return nil
	}

	for _, layout := range []string{"2006-01-02", "02/01/2006", "2006/01/02"} {
		if parsed, err := time.Parse(layout, summary.DocumentExpiry); err == nil {
			return &parsed
		}
	}

	return nil
}

func valueOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
