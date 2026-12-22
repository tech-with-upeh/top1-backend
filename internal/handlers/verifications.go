package handlers

import (
	"errors"
	"log/slog"
	"net/http"
	"uuid"

	"top1/internal/services"
	"top1/internal/services/didit"

	"github.com/gin-gonic/gin"
)

type VerificationHandler struct {
	verificationService *services.VerificationService
}

func NewVerificationHandler(
	verificationService *services.VerificationService,
) *VerificationHandler {
	return &VerificationHandler{verificationService: verificationService}
}

type RepresentativeVerificationStartRequest struct {
	// Consent must be true: the client is expected to show the disclosure
	// before opening the hosted flow, and the timestamp is stored server-side.
	Consent bool `json:"consent"`
}

// StartRepresentativeVerification godoc
//
// @Summary      Start representative (tier 2) verification
// @Description  Creates a Didit hosted KYC session for the authorized representative of the business and returns its URL. A previously approved verification is reused for the same user, upgrading the business without a new session.
// @Tags         Verifications
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Business profile ID"
// @Param        request body RepresentativeVerificationStartRequest true "Consent"
// @Success      201 {object} models.RepresentativeVerificationStart "Session created"
// @Success      200 {object} models.RepresentativeVerificationStart "Existing session or approval reused"
// @Failure      400 {object} map[string]string "Consent missing or invalid business ID"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      404 {object} map[string]string "Business profile not found"
// @Failure      403 {object} map[string]string "Member role cannot represent the business"
// @Failure      409 {object} map[string]string "Business is already representative verified"
// @Failure      429 {object} map[string]string "Rate limit exceeded"
// @Failure      503 {object} map[string]string "Identity verification is unavailable"
// @Router       /businesses/{id}/verifications/representative/session [post]
func (h *VerificationHandler) StartRepresentativeVerification(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	businessID, ok := businessIDParam(c)
	if !ok {
		return
	}

	var req RepresentativeVerificationStartRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Invalid verification request",
		})
		return
	}

	start, err := h.verificationService.StartRepresentativeVerification(
		c.Request.Context(),
		userID,
		businessID,
		req.Consent,
	)
	if err != nil {
		h.writeError(c, err, "start representative verification")
		return
	}

	status := http.StatusCreated
	if start.Reused {
		status = http.StatusOK
	}

	c.JSON(status, start)
}

// GetRepresentativeVerification godoc
//
// @Summary      Get representative (tier 2) verification
// @Description  Returns the latest representative verification attempt for the business: status, decision summary and timestamps. Identity document data is masked.
// @Tags         Verifications
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Business profile ID"
// @Success      200 {object} models.RepresentativeVerification "Verification state"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      404 {object} map[string]string "Business or verification not found"
// @Router       /businesses/{id}/verifications/representative [get]
func (h *VerificationHandler) GetRepresentativeVerification(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	businessID, ok := businessIDParam(c)
	if !ok {
		return
	}

	verification, err := h.verificationService.GetRepresentativeVerification(
		c.Request.Context(),
		userID,
		businessID,
	)
	if err != nil {
		h.writeError(c, err, "get representative verification")
		return
	}

	c.JSON(http.StatusOK, verification)
}

// RefreshRepresentativeVerification godoc
//
// @Summary      Reconcile representative (tier 2) verification
// @Description  Fetches the provider decision for the latest session and applies it. Use when a webhook delivery may have been missed.
// @Tags         Verifications
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Business profile ID"
// @Success      200 {object} models.RepresentativeVerification "Updated verification state"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      404 {object} map[string]string "Business or verification not found"
// @Failure      503 {object} map[string]string "Identity verification is unavailable"
// @Router       /businesses/{id}/verifications/representative/refresh [post]
func (h *VerificationHandler) RefreshRepresentativeVerification(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	businessID, ok := businessIDParam(c)
	if !ok {
		return
	}

	verification, err := h.verificationService.RefreshRepresentativeVerification(
		c.Request.Context(),
		userID,
		businessID,
	)
	if err != nil {
		h.writeError(c, err, "refresh representative verification")
		return
	}

	c.JSON(http.StatusOK, verification)
}

type BusinessVerificationStartRequest struct {
	// Consent must be true: the initiator confirms they are authorized to
	// verify the business, and the timestamp is stored server-side.
	Consent bool `json:"consent"`
}

// StartBusinessVerification godoc
//
// @Summary      Start business (tier 3) verification
// @Description  Creates a Didit hosted KYB (registry) session for the business and returns its URL. Requires tier 2 (representative verification) first. A live session for the business is reused while its URL is younger than 7 days.
// @Tags         Verifications
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Business profile ID"
// @Param        request body BusinessVerificationStartRequest true "Consent"
// @Success      201 {object} models.BusinessVerificationStart "Session created"
// @Success      200 {object} models.BusinessVerificationStart "Live session reused"
// @Failure      400 {object} map[string]string "Consent missing or invalid business ID"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      403 {object} map[string]string "Member role cannot verify the business"
// @Failure      404 {object} map[string]string "Business profile not found"
// @Failure      409 {object} map[string]string "Tier 2 required or business already verified"
// @Failure      429 {object} map[string]string "Rate limit exceeded"
// @Failure      503 {object} map[string]string "Identity verification is unavailable"
// @Router       /businesses/{id}/verifications/business/session [post]
func (h *VerificationHandler) StartBusinessVerification(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	businessID, ok := businessIDParam(c)
	if !ok {
		return
	}

	var req BusinessVerificationStartRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Invalid verification request",
		})
		return
	}

	start, err := h.verificationService.StartBusinessVerification(
		c.Request.Context(),
		userID,
		businessID,
		req.Consent,
	)
	if err != nil {
		h.writeError(c, err, "start business verification")
		return
	}

	status := http.StatusCreated
	if start.Reused {
		status = http.StatusOK
	}

	c.JSON(status, start)
}

// GetBusinessVerification godoc
//
// @Summary      Get business (tier 3) verification
// @Description  Returns the latest business verification attempt for the business: status, registry summary and timestamps.
// @Tags         Verifications
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Business profile ID"
// @Success      200 {object} models.BusinessVerification "Verification state"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      404 {object} map[string]string "Business or verification not found"
// @Router       /businesses/{id}/verifications/business [get]
func (h *VerificationHandler) GetBusinessVerification(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	businessID, ok := businessIDParam(c)
	if !ok {
		return
	}

	verification, err := h.verificationService.GetBusinessVerification(
		c.Request.Context(),
		userID,
		businessID,
	)
	if err != nil {
		h.writeError(c, err, "get business verification")
		return
	}

	c.JSON(http.StatusOK, verification)
}

// RefreshBusinessVerification godoc
//
// @Summary      Reconcile business (tier 3) verification
// @Description  Fetches the provider decision for the latest KYB session and applies it. Use when a webhook delivery may have been missed.
// @Tags         Verifications
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Business profile ID"
// @Success      200 {object} models.BusinessVerification "Updated verification state"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      404 {object} map[string]string "Business or verification not found"
// @Failure      503 {object} map[string]string "Identity verification is unavailable"
// @Router       /businesses/{id}/verifications/business/refresh [post]
func (h *VerificationHandler) RefreshBusinessVerification(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	businessID, ok := businessIDParam(c)
	if !ok {
		return
	}

	verification, err := h.verificationService.RefreshBusinessVerification(
		c.Request.Context(),
		userID,
		businessID,
	)
	if err != nil {
		h.writeError(c, err, "refresh business verification")
		return
	}

	c.JSON(http.StatusOK, verification)
}

func businessIDParam(c *gin.Context) (string, bool) {
	businessID := c.Param("id")
	if _, err := uuid.Parse(businessID); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Invalid business profile ID",
		})
		return "", false
	}

	return businessID, true
}

func (h *VerificationHandler) writeError(
	c *gin.Context,
	err error,
	action string,
) {
	switch {
	case errors.Is(err, services.ErrConsentRequired):
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Consent is required before starting verification",
			"field": "consent",
		})
	case errors.Is(err, services.ErrRoleNotEligible):
		c.JSON(http.StatusForbidden, gin.H{
			"error": "Your role on this business cannot start identity verification",
		})
	case errors.Is(err, services.ErrBusinessRoleNotEligible):
		c.JSON(http.StatusForbidden, gin.H{
			"error": "Your role on this business cannot start business verification",
		})
	case errors.Is(err, services.ErrAlreadyRepresentativeVerified):
		c.JSON(http.StatusConflict, gin.H{
			"error": "Business is already representative verified",
		})
	case errors.Is(err, services.ErrAlreadyBusinessVerified):
		c.JSON(http.StatusConflict, gin.H{
			"error": "Business is already legally verified",
		})
	case errors.Is(err, services.ErrTier2Required):
		c.JSON(http.StatusConflict, gin.H{
			"error": "Representative verification (tier 2) is required before business verification",
		})
	case errors.Is(err, services.ErrVerificationUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": "Identity verification is unavailable",
		})
	case errors.Is(err, services.ErrVerificationNotFound):
		c.JSON(http.StatusNotFound, gin.H{
			"error": "Representative verification not found",
		})
	case errors.Is(err, services.ErrBusinessVerificationNotFound):
		c.JSON(http.StatusNotFound, gin.H{
			"error": "Business verification not found",
		})
	case errors.Is(err, services.ErrBusinessProfileNotFound),
		errors.Is(err, didit.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{
			"error": "Business or verification not found",
		})
	case errors.Is(err, didit.ErrUnauthorized):
		slog.Error("verification.provider_unauthorized",
			"action", action,
			"error", err,
		)
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": "Identity verification is unavailable",
		})
	default:
		slog.Error("verification.request_failed", "action", action, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Something went wrong",
		})
	}
}
