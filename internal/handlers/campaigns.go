package handlers

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"top1/internal/models"
	"top1/internal/services"

	"github.com/gin-gonic/gin"
)

type CampaignService interface {
	CreateCampaign(
		ctx context.Context,
		ownerUserID string,
		title string,
		description string,
		currency string,
		budgetMinor int64,
	) (*models.Campaign, error)
	GetCampaign(ctx context.Context, ownerUserID string, campaignID string) (*models.Campaign, error)
	ListCampaigns(
		ctx context.Context,
		ownerUserID string,
		limit int,
		offset int,
	) (*models.CampaignListResponse, error)
	FundCampaign(ctx context.Context, ownerUserID string, campaignID string) (*models.Campaign, error)
	CloseCampaign(ctx context.Context, ownerUserID string, campaignID string) (*models.Campaign, error)
	AwardCampaign(
		ctx context.Context,
		adminUserID string,
		campaignID string,
		creatorUserID string,
		amountMinor int64,
		idempotencyKey string,
	) (*models.CampaignAward, bool, error)
	ListCampaignAwards(
		ctx context.Context,
		ownerUserID string,
		campaignID string,
		limit int,
		offset int,
	) (*models.CampaignAwardListResponse, error)
}

type CampaignHandler struct {
	service CampaignService
}

func NewCampaignHandler(service CampaignService) *CampaignHandler {
	return &CampaignHandler{service: service}
}

type CreateCampaignRequest struct {
	Title       string `json:"title" example:"Summer launch"`
	Description string `json:"description" example:"Creator campaign for summer launch"`
	Currency    string `json:"currency" example:"NGN"`
	BudgetMinor int64  `json:"budget_minor" example:"500000"`
}

type AwardCampaignRequest struct {
	CreatorUserID string `json:"creator_user_id" example:"00000000-0000-0000-0000-000000000000"`
	AmountMinor   int64  `json:"amount_minor" example:"100000"`
}

// Create godoc
//
// @Summary      Create a draft campaign
// @Description  Creates a draft campaign owned by the authenticated user. Budget is stored in integer minor units (100 to 1000000000) in the owner's wallet base currency. Funding is a separate call that moves the full budget from the owner's available wallet into campaign escrow.
// @Tags         Campaigns
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        request body CreateCampaignRequest true "Campaign details"
// @Success      201 {object} models.Campaign "Campaign created"
// @Failure      400 {object} map[string]string "Invalid campaign fields"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /campaigns [post]
func (h *CampaignHandler) Create(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	var request CreateCampaignRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}
	campaign, err := h.service.CreateCampaign(
		c.Request.Context(),
		userID,
		request.Title,
		request.Description,
		request.Currency,
		request.BudgetMinor,
	)
	if err != nil {
		h.writeError(c, userID, err, "create campaign")
		return
	}
	c.JSON(http.StatusCreated, campaign)
}

// List godoc
//
// @Summary      List owned campaigns
// @Description  Returns campaigns owned by the authenticated user, newest first.
// @Tags         Campaigns
// @Produce      json
// @Security     BearerAuth
// @Param        limit query int false "Page size (default 20, max 100)"
// @Param        offset query int false "Page offset"
// @Success      200 {object} models.CampaignListResponse "Campaigns"
// @Failure      400 {object} map[string]string "Invalid pagination"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /campaigns [get]
func (h *CampaignHandler) List(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	limit, offset, ok := parsePaginationQuery(c)
	if !ok {
		return
	}
	response, err := h.service.ListCampaigns(c.Request.Context(), userID, limit, offset)
	if err != nil {
		h.writeError(c, userID, err, "list campaigns")
		return
	}
	c.JSON(http.StatusOK, response)
}

// Get godoc
//
// @Summary      Get an owned campaign
// @Description  Returns one campaign owned by the authenticated user with escrow status and funded/allocated/refunded minor-unit totals.
// @Tags         Campaigns
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Campaign ID"
// @Success      200 {object} models.Campaign "Campaign"
// @Failure      400 {object} map[string]string "Invalid campaign ID"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      404 {object} map[string]string "Campaign not found"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /campaigns/{id} [get]
func (h *CampaignHandler) Get(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	campaign, err := h.service.GetCampaign(c.Request.Context(), userID, c.Param("id"))
	if err != nil {
		h.writeError(c, userID, err, "get campaign")
		return
	}
	c.JSON(http.StatusOK, campaign)
}

// Fund godoc
//
// @Summary      Fund a campaign from available wallet balance
// @Description  Moves the campaign's full budget from the owner's available wallet into ledger-backed campaign escrow and marks the campaign active. Repeating on an already-active campaign returns it without posting again. Insufficient available balance returns 400.
// @Tags         Campaigns
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Campaign ID"
// @Success      200 {object} models.Campaign "Funded campaign"
// @Failure      400 {object} map[string]string "Invalid ID or insufficient available balance"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      404 {object} map[string]string "Campaign not found"
// @Failure      409 {object} map[string]string "Campaign is not fundable"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /campaigns/{id}/fund [post]
func (h *CampaignHandler) Fund(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	campaign, err := h.service.FundCampaign(c.Request.Context(), userID, c.Param("id"))
	if err != nil {
		h.writeError(c, userID, err, "fund campaign")
		return
	}
	c.JSON(http.StatusOK, campaign)
}

// Close godoc
//
// @Summary      Close a campaign and refund remaining escrow
// @Description  Closes a draft campaign or refunds the unallocated escrow balance of an active campaign back to the owner's available wallet. Closing is idempotent once closed; active campaigns with pending awards return 409.
// @Tags         Campaigns
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Campaign ID"
// @Success      200 {object} models.Campaign "Closed campaign"
// @Failure      400 {object} map[string]string "Invalid campaign ID"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      404 {object} map[string]string "Campaign not found"
// @Failure      409 {object} map[string]string "Campaign cannot be closed"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /campaigns/{id}/close [post]
func (h *CampaignHandler) Close(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	campaign, err := h.service.CloseCampaign(c.Request.Context(), userID, c.Param("id"))
	if err != nil {
		h.writeError(c, userID, err, "close campaign")
		return
	}
	c.JSON(http.StatusOK, campaign)
}

// ListAwards godoc
//
// @Summary      List campaign awards
// @Description  Returns awards released from the authenticated owner's campaign to creators, newest first.
// @Tags         Campaigns
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Campaign ID"
// @Param        limit query int false "Page size (default 20, max 100)"
// @Param        offset query int false "Page offset"
// @Success      200 {object} models.CampaignAwardListResponse "Campaign awards"
// @Failure      400 {object} map[string]string "Invalid ID or pagination"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      404 {object} map[string]string "Campaign not found"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /campaigns/{id}/awards [get]
func (h *CampaignHandler) ListAwards(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	limit, offset, ok := parsePaginationQuery(c)
	if !ok {
		return
	}
	response, err := h.service.ListCampaignAwards(
		c.Request.Context(),
		userID,
		c.Param("id"),
		limit,
		offset,
	)
	if err != nil {
		h.writeError(c, userID, err, "list campaign awards")
		return
	}
	c.JSON(http.StatusOK, response)
}

// Award godoc
//
// @Summary      Award campaign funds to a creator (admin)
// @Description  Admin-only. Releases funds from an active campaign's escrow ledger account to the creator's available wallet and records a durable award. Optional Idempotency-Key replays the released award (200) and rejects reuse with different creator/amount (409).
// @Tags         Admin Campaigns
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Campaign ID"
// @Param        Idempotency-Key header string false "Optional award idempotency key"
// @Param        request body AwardCampaignRequest true "Creator and amount"
// @Success      201 {object} models.CampaignAward "Award released"
// @Success      200 {object} models.CampaignAward "Existing award replayed"
// @Failure      400 {object} map[string]string "Invalid award request"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      403 {object} map[string]string "Admin only"
// @Failure      404 {object} map[string]string "Campaign or creator not found"
// @Failure      409 {object} map[string]string "Campaign state, allocation, or idempotency conflict"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /admin/campaigns/{id}/awards [post]
func (h *CampaignHandler) Award(c *gin.Context) {
	adminUserID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	var request AwardCampaignRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}
	award, created, err := h.service.AwardCampaign(
		c.Request.Context(),
		adminUserID,
		c.Param("id"),
		request.CreatorUserID,
		request.AmountMinor,
		c.GetHeader("Idempotency-Key"),
	)
	if err != nil {
		h.writeError(c, adminUserID, err, "award campaign funds")
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	c.JSON(status, award)
}

func (h *CampaignHandler) writeError(
	c *gin.Context,
	userID string,
	err error,
	operation string,
) {
	switch {
	case errors.Is(err, services.ErrCampaignInvalidUserID):
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
	case errors.Is(err, services.ErrCampaignInvalidID):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid campaign id"})
	case errors.Is(err, services.ErrCampaignInvalidCreatorID):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid creator user id"})
	case errors.Is(err, services.ErrCampaignNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "Campaign not found"})
	case errors.Is(err, services.ErrCampaignCreatorNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "Creator not found"})
	case errors.Is(err, services.ErrCampaignInvalidTitle):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Title must be 1-200 characters"})
	case errors.Is(err, services.ErrCampaignInvalidDescription):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Description is too long"})
	case errors.Is(err, services.ErrCampaignInvalidCurrency):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Currency must match your wallet base currency"})
	case errors.Is(err, services.ErrCampaignInvalidBudget):
		c.JSON(http.StatusBadRequest, gin.H{"error": "budget_minor must be between 100 and 1000000000"})
	case errors.Is(err, services.ErrCampaignInvalidAmount):
		c.JSON(http.StatusBadRequest, gin.H{"error": "amount_minor must be positive"})
	case errors.Is(err, services.ErrCampaignInvalidIdempotency):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Idempotency-Key is invalid"})
	case errors.Is(err, services.ErrCampaignAwardConflict):
		c.JSON(http.StatusConflict, gin.H{"error": "Idempotency-Key was already used with different award parameters"})
	case errors.Is(err, services.ErrCampaignAwardFailed):
		c.JSON(http.StatusConflict, gin.H{"error": "Campaign award previously failed; use a new Idempotency-Key"})
	case errors.Is(err, services.ErrCampaignNotFundable):
		c.JSON(http.StatusConflict, gin.H{"error": "Campaign is not fundable"})
	case errors.Is(err, services.ErrCampaignNotActive):
		c.JSON(http.StatusConflict, gin.H{"error": "Campaign is not active"})
	case errors.Is(err, services.ErrCampaignNotClosable):
		c.JSON(http.StatusConflict, gin.H{"error": "Campaign cannot be closed"})
	case errors.Is(err, services.ErrCampaignAllocationExceeded):
		c.JSON(http.StatusConflict, gin.H{"error": "Award exceeds available campaign budget"})
	case errors.Is(err, services.ErrCampaignCreatorCurrencyMismatch):
		c.JSON(http.StatusConflict, gin.H{"error": "Creator wallet currency does not match campaign currency"})
	case errors.Is(err, services.ErrCampaignInsufficientFunds):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Insufficient available wallet balance"})
	default:
		slog.Error("Failed to "+operation, "user_id", userID, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Something went wrong"})
	}
}

func parsePaginationQuery(c *gin.Context) (int, int, bool) {
	limit := 20
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid limit"})
			return 0, 0, false
		}
		limit = parsed
	}
	offset := 0
	if raw := strings.TrimSpace(c.Query("offset")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid offset"})
			return 0, 0, false
		}
		offset = parsed
	}
	return limit, offset, true
}
