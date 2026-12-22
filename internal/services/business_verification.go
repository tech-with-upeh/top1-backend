package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"top1/internal/models"
	"top1/internal/repo"
	"top1/internal/services/didit"
	"top1/internal/services/mail"
)

// StartBusinessVerification creates (or reuses) a Didit hosted KYB session for
// a business that already has tier 2. Tier 3 is per-legal-entity, so there is
// no cross-business reuse. Consent must be explicitly given and is stored
// before the provider is called.
func (s *VerificationService) StartBusinessVerification(
	ctx context.Context,
	userID string,
	businessID string,
	consent bool,
) (*models.BusinessVerificationStart, error) {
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

	if business.VerificationTier >= models.BusinessTierLegallyVerified {
		return nil, ErrAlreadyBusinessVerified
	}

	if business.VerificationTier < models.BusinessTierRepresentativeVerified {
		return nil, ErrTier2Required
	}

	if !models.CanVerifyBusiness(business.MemberRole) {
		return nil, ErrBusinessRoleNotEligible
	}

	userUUID, err := parseUserUUID(userID)
	if err != nil {
		return nil, err
	}

	// A live session for this business is reused instead of paying for a
	// second one, provided its hosted URL has not aged out.
	live, err := s.verifications.GetLiveBusinessByProfileID(ctx, business.ID)
	if err == nil {
		expires := live.CreatedAt.Add(businessVerificationSessionTTL)
		fresh := time.Now().Before(expires)

		if fresh && live.SessionURL != nil && *live.SessionURL != "" {
			return &models.BusinessVerificationStart{
				SessionID:    valueOrEmpty(live.ProviderSessionID),
				URL:          *live.SessionURL,
				ExpiresAt:    &expires,
				Reused:       true,
				Status:       live.Status,
				Verification: mapBusinessAPI(live),
			}, nil
		}

		live.Status = models.BusinessVerificationExpired
		if updateErr := s.verifications.UpdateBusiness(ctx, live); updateErr != nil {
			slog.Error("business_verification.expire_stale_session_failed",
				"profile_id", business.ID.String(),
				"error", updateErr,
			)
		}
	} else if !errors.Is(err, repo.ErrBusinessVerificationNotFound) {
		return nil, err
	}

	callback := strings.TrimRight(s.cfg.AppUrl, "/") +
		"/business/" + business.ID.String() + "/verification?status=done&tier=3"

	session, err := s.didit.CreateSession(ctx, didit.CreateSessionInput{
		WorkflowID: s.cfg.DiditKYBWorkflowID,
		VendorData: userID,
		Callback:   callback,
		Metadata: map[string]any{
			"business_profile_id": business.ID.String(),
			"tier":                3,
		},
	})
	if err != nil {
		slog.Error("business_verification.session_create_failed",
			"user_id", userID,
			"profile_id", business.ID.String(),
			"error", err,
		)
		return nil, fmt.Errorf("create business verification session: %w", err)
	}

	stored, err := s.verifications.CreateBusinessSession(
		ctx,
		business.ID,
		userUUID,
		session.SessionID,
		session.URL,
	)
	if err != nil {
		return nil, err
	}

	expires := stored.CreatedAt.Add(businessVerificationSessionTTL)

	return &models.BusinessVerificationStart{
		SessionID: session.SessionID,
		URL:       session.URL,
		ExpiresAt: &expires,
		Status:    stored.Status,
	}, nil
}

// GetBusinessVerification returns the latest tier-3 attempt for a business the
// authenticated user is an active member of.
func (s *VerificationService) GetBusinessVerification(
	ctx context.Context,
	userID string,
	businessID string,
) (*models.BusinessVerification, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	business, err := s.businesses.GetByID(ctx, userID, businessID)
	if err != nil {
		return nil, err
	}

	session, err := s.verifications.GetLatestBusinessByProfileID(ctx, business.ID)
	if err != nil {
		return nil, translateVerificationError(err)
	}

	return mapBusinessAPI(session), nil
}

// RefreshBusinessVerification reconciles the latest KYB session against Didit
// directly, using the same transition logic as the webhook.
func (s *VerificationService) RefreshBusinessVerification(
	ctx context.Context,
	userID string,
	businessID string,
) (*models.BusinessVerification, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	if !s.cfg.DiditEnabled() {
		return nil, ErrVerificationUnavailable
	}

	business, err := s.businesses.GetByID(ctx, userID, businessID)
	if err != nil {
		return nil, err
	}

	session, err := s.verifications.GetLatestBusinessByProfileID(ctx, business.ID)
	if err != nil {
		return nil, translateVerificationError(err)
	}

	if session.ProviderSessionID == nil || *session.ProviderSessionID == "" {
		return mapBusinessAPI(session), nil
	}

	decision, err := s.didit.GetDecision(ctx, *session.ProviderSessionID)
	if err != nil {
		return nil, err
	}

	if err := s.applyBusinessDecision(
		ctx,
		session,
		decision.Status,
		nil,
		decision.Checks(),
	); err != nil {
		return nil, err
	}

	updated, err := s.verifications.GetLatestBusinessByProfileID(ctx, business.ID)
	if err != nil {
		return nil, err
	}

	return mapBusinessAPI(updated), nil
}

// applyBusinessDecision maps a Didit KYB status onto local state, persists it,
// advances the business to tier 3 on approval, and queues the matching email.
func (s *VerificationService) applyBusinessDecision(
	ctx context.Context,
	session *models.BusinessVerificationSession,
	statusLiteral string,
	resubmit *diditResubmitInfo,
	decision *didit.Decision,
) error {
	internal, known := mapDiditStatus(statusLiteral)
	if !known {
		return nil
	}

	// Tier 3 approval is sticky: late or out-of-order non-approved statuses
	// must never regress the attempt or revoke a verified business.
	if isRegression(session.Status, internal) {
		slog.Info("business_verification.ignored_after_approval",
			"profile_id", session.ProfileID.String(),
			"status", internal,
		)
		return nil
	}

	previous := session.Status
	session.Status = internal

	if decision != nil {
		session.Summary = buildBusinessSummary(decision)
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
	case models.BusinessVerificationApproved:
		now := time.Now()
		if session.DecidedAt == nil {
			session.DecidedAt = &now
		}
	case models.BusinessVerificationDeclined,
		models.BusinessVerificationExpired,
		models.BusinessVerificationKYCExpired:
		now := time.Now()
		if session.DecidedAt == nil {
			session.DecidedAt = &now
		}
		if internal == models.BusinessVerificationDeclined && session.FailureReason == nil {
			reason := declineReason(decision)
			session.FailureReason = &reason
		}
	}

	if err := s.verifications.UpdateBusiness(ctx, session); err != nil {
		return err
	}

	if internal == models.BusinessVerificationApproved {
		role, roleErr := s.members.GetRole(ctx, session.ProfileID, session.UserID)
		if roleErr != nil && !errors.Is(roleErr, repo.ErrBusinessMemberNotFound) {
			return roleErr
		}
		var rolePtr *string
		if roleErr == nil {
			rolePtr = &role
		}

		if err := s.verifications.SetBusinessVerified(
			ctx,
			session.ProfileID,
			session.UserID,
			rolePtr,
			session.Summary,
		); err != nil {
			return err
		}
	}

	if internal == previous {
		return nil
	}

	businessName := s.businessNameFor(ctx, session.ProfileID, session.UserID)
	businessURL := s.businessURL(session.ProfileID.String())

	switch internal {
	case models.BusinessVerificationApproved:
		s.sendBusinessApprovedEmail(ctx, session, businessName)
	case models.BusinessVerificationDeclined:
		s.sendBusinessDeclinedEmail(ctx, session, businessName, businessURL)
	case models.BusinessVerificationResubmitted:
		s.sendBusinessResubmittedEmail(ctx, session, businessName, businessURL)
	}

	slog.Info("business_verification.status_applied",
		"profile_id", session.ProfileID.String(),
		"status", internal,
		"previous", previous,
	)

	return nil
}

func buildBusinessSummary(decision *didit.Decision) *models.BusinessVerificationSummary {
	summary := &models.BusinessVerificationSummary{}
	if decision == nil || len(decision.RegistryChecks) == 0 {
		return summary
	}

	check := decision.RegistryChecks[0]
	if check.Company == nil {
		return summary
	}

	company := check.Company
	summary.LegalName = company.CompanyName
	summary.RegistrationNumber = company.RegistrationNumber
	summary.CountryCode = company.CountryCode
	summary.RegistryStatus = company.RegistryStatus
	summary.CompanyType = company.CompanyType
	summary.IncorporationDate = company.IncorporationDate
	summary.RegisteredAddress = company.RegisteredAddress
	isFromRegistry := company.IsFromRegistry
	summary.IsFromRegistry = &isFromRegistry
	summary.VerificationStatus = company.VerificationStatus

	return summary
}

func mapBusinessAPI(session *models.BusinessVerificationSession) *models.BusinessVerification {
	return &models.BusinessVerification{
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

func (s *VerificationService) businessNameFor(
	ctx context.Context,
	profileID, userID interface{ String() string },
) string {
	business, err := s.businesses.GetByID(ctx, userID.String(), profileID.String())
	if err != nil {
		return "your business"
	}
	return business.DisplayName
}

func (s *VerificationService) sendBusinessApprovedEmail(
	ctx context.Context,
	session *models.BusinessVerificationSession,
	businessName string,
) {
	user, err := s.authRepo.GetUserByID(ctx, session.UserID.String())
	if err != nil {
		slog.Error("business_verification.email_user_lookup_failed",
			"user_id", session.UserID.String(),
			"error", err,
		)
		return
	}

	body, err := mail.RenderBusinessVerificationApprovedEmail(
		mail.BusinessVerificationEmailData{
			FirstName:    user.FirstName,
			DisplayName:  businessName,
			DashboardURL: s.businessURL(session.ProfileID.String()),
		},
	)
	if err != nil {
		slog.Error("business_verification.approved_email_render_failed", "error", err)
		return
	}

	if _, err := s.taskClient.SendEmail(
		ctx,
		"business-verification-approved:"+session.ID.String(),
		businessVerificationEmailType,
		user.Email,
		"Your business is legally verified on Top1",
		body,
		true,
	); err != nil {
		slog.Error("business_verification.approved_email_enqueue_failed",
			"user_id", session.UserID.String(),
			"error", err,
		)
	}
}

func (s *VerificationService) sendBusinessDeclinedEmail(
	ctx context.Context,
	session *models.BusinessVerificationSession,
	businessName string,
	businessURL string,
) {
	user, err := s.authRepo.GetUserByID(ctx, session.UserID.String())
	if err != nil {
		slog.Error("business_verification.email_user_lookup_failed",
			"user_id", session.UserID.String(),
			"error", err,
		)
		return
	}

	reason := "The business check did not pass."
	if session.FailureReason != nil && strings.TrimSpace(*session.FailureReason) != "" {
		reason = *session.FailureReason
	}

	body, err := mail.RenderBusinessVerificationDeclinedEmail(
		mail.BusinessVerificationEmailData{
			FirstName:    user.FirstName,
			DisplayName:  businessName,
			DashboardURL: businessURL,
			Reason:       reason,
		},
	)
	if err != nil {
		slog.Error("business_verification.declined_email_render_failed", "error", err)
		return
	}

	if _, err := s.taskClient.SendEmail(
		ctx,
		"business-verification-declined:"+session.ID.String(),
		businessVerificationEmailType,
		user.Email,
		"Your Top1 business check needs another try",
		body,
		true,
	); err != nil {
		slog.Error("business_verification.declined_email_enqueue_failed",
			"user_id", session.UserID.String(),
			"error", err,
		)
	}
}

func (s *VerificationService) sendBusinessResubmittedEmail(
	ctx context.Context,
	session *models.BusinessVerificationSession,
	businessName string,
	businessURL string,
) {
	user, err := s.authRepo.GetUserByID(ctx, session.UserID.String())
	if err != nil {
		slog.Error("business_verification.email_user_lookup_failed",
			"user_id", session.UserID.String(),
			"error", err,
		)
		return
	}

	reason := "The reviewer asked for one more attempt."
	if session.FailureReason != nil && strings.TrimSpace(*session.FailureReason) != "" {
		reason = *session.FailureReason
	}

	body, err := mail.RenderBusinessVerificationResubmittedEmail(
		mail.BusinessVerificationEmailData{
			FirstName:    user.FirstName,
			DisplayName:  businessName,
			DashboardURL: businessURL,
			Reason:       reason,
		},
	)
	if err != nil {
		slog.Error("business_verification.resubmitted_email_render_failed", "error", err)
		return
	}

	if _, err := s.taskClient.SendEmail(
		ctx,
		"business-verification-resubmitted:"+session.ID.String(),
		businessVerificationEmailType,
		user.Email,
		"Action needed: retry your Top1 business check",
		body,
		true,
	); err != nil {
		slog.Error("business_verification.resubmitted_email_enqueue_failed",
			"user_id", session.UserID.String(),
			"error", err,
		)
	}
}
