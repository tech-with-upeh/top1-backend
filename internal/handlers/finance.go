package handlers

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"top1/internal/models"
	"top1/internal/services"

	"github.com/gin-gonic/gin"
)

type FinanceService interface {
	ListPaymentIntents(
		ctx context.Context,
		status string,
		limit int,
		offset int,
	) (*models.PaymentIntentListResponse, error)
	ListWebhookEvents(
		ctx context.Context,
		status string,
		limit int,
		offset int,
	) (*models.WebhookEventListResponse, error)
	Summary(ctx context.Context) (*models.FinanceSummary, error)
	AdminListPayouts(
		ctx context.Context,
		status string,
		limit int,
		offset int,
	) (*models.PayoutListResponse, error)
	AdminRefreshPayout(ctx context.Context, payoutID string) (*models.Payout, error)
}

type FinanceHandler struct {
	service FinanceService
}

func NewFinanceHandler(service FinanceService) *FinanceHandler {
	return &FinanceHandler{service: service}
}

// ListPaymentIntents godoc
//
// @Summary      List payment intents (admin finance)
// @Description  Admin-only paginated payment intents, newest first, optionally filtered by status.
// @Tags         Admin Finance
// @Produce      json
// @Security     BearerAuth
// @Param        status query string false "Filter by intent status"
// @Param        limit query int false "Page size (default 20, max 100)"
// @Param        offset query int false "Page offset"
// @Success      200 {object} models.PaymentIntentListResponse "Payment intents"
// @Failure      400 {object} map[string]string "Invalid filter or pagination"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      403 {object} map[string]string "Admin only"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /admin/payments/intents [get]
func (h *FinanceHandler) ListPaymentIntents(c *gin.Context) {
	limit, offset, ok := parsePaginationQuery(c)
	if !ok {
		return
	}
	response, err := h.service.ListPaymentIntents(
		c.Request.Context(),
		c.Query("status"),
		limit,
		offset,
	)
	if err != nil {
		h.writeError(c, err, "admin list payment intents")
		return
	}
	c.JSON(http.StatusOK, response)
}

// ListWebhookEvents godoc
//
// @Summary      List Flutterwave webhook events (admin finance)
// @Description  Admin-only paginated archived webhook deliveries, newest first, optionally filtered by status.
// @Tags         Admin Finance
// @Produce      json
// @Security     BearerAuth
// @Param        status query string false "Filter by webhook status"
// @Param        limit query int false "Page size (default 20, max 100)"
// @Param        offset query int false "Page offset"
// @Success      200 {object} models.WebhookEventListResponse "Webhook events"
// @Failure      400 {object} map[string]string "Invalid filter or pagination"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      403 {object} map[string]string "Admin only"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /admin/payments/webhooks [get]
func (h *FinanceHandler) ListWebhookEvents(c *gin.Context) {
	limit, offset, ok := parsePaginationQuery(c)
	if !ok {
		return
	}
	response, err := h.service.ListWebhookEvents(
		c.Request.Context(),
		c.Query("status"),
		limit,
		offset,
	)
	if err != nil {
		h.writeError(c, err, "admin list webhook events")
		return
	}
	c.JSON(http.StatusOK, response)
}

// Summary godoc
//
// @Summary      Finance summary (admin)
// @Description  Admin-only finance overview: payment intent, webhook event, and payout counts by status plus ledger balance totals grouped by account type and currency.
// @Tags         Admin Finance
// @Produce      json
// @Security     BearerAuth
// @Success      200 {object} models.FinanceSummary "Finance summary"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      403 {object} map[string]string "Admin only"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /admin/payments/summary [get]
func (h *FinanceHandler) Summary(c *gin.Context) {
	summary, err := h.service.Summary(c.Request.Context())
	if err != nil {
		h.writeError(c, err, "admin finance summary")
		return
	}
	c.JSON(http.StatusOK, summary)
}

func (h *FinanceHandler) writeError(c *gin.Context, err error, operation string) {
	if errors.Is(err, services.ErrFinanceInvalidStatus) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid status filter"})
		return
	}
	slog.Error("Failed to "+operation, "error", err)
	c.JSON(http.StatusInternalServerError, gin.H{"error": "Something went wrong"})
}
