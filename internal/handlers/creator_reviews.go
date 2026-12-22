package handlers

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"top1/internal/models"
	"top1/internal/services"

	"github.com/gin-gonic/gin"
)

type CreatorReviewHandler struct {
	reviewService *services.CreatorReviewService
}

func NewCreatorReviewHandler(reviewService *services.CreatorReviewService) *CreatorReviewHandler {
	return &CreatorReviewHandler{reviewService: reviewService}
}

type CreatorReviewDecisionRequest struct {
	Reason string `json:"reason" binding:"omitempty,max=500"`
}

// List godoc
//
// @Summary      List creator reviews
// @Description  Admin review queue. Pending reviews are ordered by their auto-decision deadline first. Requires an admin user ID in ADMIN_USER_IDS.
// @Tags         Admin Creator Reviews
// @Produce      json
// @Security     BearerAuth
// @Param        status query string false "Filter by review status" Enums(fetching, pending_review, needs_manual_review, approved, rejected)
// @Param        limit query int false "Page size (default 20, max 100)"
// @Param        offset query int false "Page offset"
// @Success      200 {object} models.CreatorReviewList "Creator reviews"
// @Failure      400 {object} map[string]string "Invalid query"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      403 {object} map[string]string "Admin access required"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /admin/creator-reviews [get]
func (h *CreatorReviewHandler) List(c *gin.Context) {
	var status *string
	if raw := strings.TrimSpace(c.Query("status")); raw != "" {
		status = &raw
	}

	limit := 20
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid limit"})
			return
		}
		limit = parsed
	}

	offset := 0
	if raw := strings.TrimSpace(c.Query("offset")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid offset"})
			return
		}
		offset = parsed
	}

	list, err := h.reviewService.List(c.Request.Context(), status, limit, offset)
	if err != nil {
		if errors.Is(err, services.ErrCreatorReviewDecisionInvalid) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid review status"})
			return
		}
		slog.Error("Failed to list creator reviews", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Something went wrong"})
		return
	}

	c.JSON(http.StatusOK, list)
}

// Get godoc
//
// @Summary      Get a creator review
// @Description  Admin detail view of one creator review, including score signals, profile summary and social accounts.
// @Tags         Admin Creator Reviews
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Creator review ID"
// @Success      200 {object} models.CreatorReviewDetailView "Creator review detail"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      403 {object} map[string]string "Admin access required"
// @Failure      404 {object} map[string]string "Review not found"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /admin/creator-reviews/{id} [get]
func (h *CreatorReviewHandler) Get(c *gin.Context) {
	detail, err := h.reviewService.GetDetail(c.Request.Context(), c.Param("id"))
	if err != nil {
		if errors.Is(err, services.ErrCreatorReviewNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Creator review not found"})
			return
		}
		slog.Error("Failed to get creator review", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Something went wrong"})
		return
	}

	c.JSON(http.StatusOK, models.CreatorReviewDetailToView(detail))
}

// Approve godoc
//
// @Summary      Approve a creator review
// @Description  Approves a pending or manual creator review and activates the creator profile. Optional reason is recorded on the review.
// @Tags         Admin Creator Reviews
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Creator review ID"
// @Param        request body CreatorReviewDecisionRequest false "Optional approval reason"
// @Success      200 {object} models.CreatorReviewView "Review approved"
// @Failure      400 {object} map[string]string "Invalid request"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      403 {object} map[string]string "Admin access required"
// @Failure      404 {object} map[string]string "Review not found"
// @Failure      409 {object} map[string]string "Review already decided or not ready"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /admin/creator-reviews/{id}/approve [post]
func (h *CreatorReviewHandler) Approve(c *gin.Context) {
	var req CreatorReviewDecisionRequest
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid decision request"})
			return
		}
	}

	adminID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	var reason *string
	if trimmed := strings.TrimSpace(req.Reason); trimmed != "" {
		reason = &trimmed
	}

	review, err := h.reviewService.Approve(c.Request.Context(), c.Param("id"), adminID, reason)
	if err != nil {
		h.writeDecisionError(c, err)
		return
	}

	c.JSON(http.StatusOK, models.CreatorReviewToView(review))
}

// Reject godoc
//
// @Summary      Reject a creator review
// @Description  Rejects a pending or manual creator review and archives the creator profile. A reason is required and included in the rejection email.
// @Tags         Admin Creator Reviews
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Creator review ID"
// @Param        request body CreatorReviewDecisionRequest true "Rejection reason"
// @Success      200 {object} models.CreatorReviewView "Review rejected"
// @Failure      400 {object} map[string]string "Invalid request"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      403 {object} map[string]string "Admin access required"
// @Failure      404 {object} map[string]string "Review not found"
// @Failure      409 {object} map[string]string "Review already decided or not ready"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /admin/creator-reviews/{id}/reject [post]
func (h *CreatorReviewHandler) Reject(c *gin.Context) {
	var req CreatorReviewDecisionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid decision request"})
		return
	}
	if strings.TrimSpace(req.Reason) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "A rejection reason is required"})
		return
	}

	adminID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	review, err := h.reviewService.Reject(c.Request.Context(), c.Param("id"), adminID, req.Reason)
	if err != nil {
		h.writeDecisionError(c, err)
		return
	}

	c.JSON(http.StatusOK, models.CreatorReviewToView(review))
}

func (h *CreatorReviewHandler) writeDecisionError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, services.ErrCreatorReviewDecisionInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid decision request"})
	case errors.Is(err, services.ErrCreatorReviewNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "Creator review not found"})
	case errors.Is(err, services.ErrCreatorReviewAlreadyDecided):
		c.JSON(http.StatusConflict, gin.H{"error": "Creator review has already been decided"})
	case errors.Is(err, services.ErrCreatorReviewNotReady):
		c.JSON(http.StatusConflict, gin.H{"error": "Creator review is not ready for a decision"})
	default:
		slog.Error("Failed to decide creator review", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Something went wrong"})
	}
}
