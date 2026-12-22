package handlers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"top1/internal/models"
	"top1/internal/services"

	"github.com/gin-gonic/gin"
)

type PayoutService interface {
	CreatePayoutWithMeta(
		ctx context.Context,
		userID string,
		amountMinor int64,
		currency string,
		corridor string,
		bankCode string,
		accountNumber string,
		accountName string,
		meta map[string]string,
		idempotencyKey string,
	) (*models.Payout, bool, error)
	GetPayout(ctx context.Context, userID string, payoutID string) (*models.Payout, error)
	ListPayouts(
		ctx context.Context,
		userID string,
		limit int,
		offset int,
	) (*models.PayoutListResponse, error)
	RefreshPayout(ctx context.Context, userID string, payoutID string) (*models.Payout, error)
	AdminListPayouts(
		ctx context.Context,
		status string,
		limit int,
		offset int,
	) (*models.PayoutListResponse, error)
	AdminRefreshPayout(ctx context.Context, payoutID string) (*models.Payout, error)
	QuotePayout(
		ctx context.Context,
		userID string,
		currency string,
		destinationCurrency string,
		destinationType string,
		destinationAmountMinor int64,
	) (*models.PayoutQuote, error)
	CreatePayoutAdvanced(
		ctx context.Context,
		request services.PayoutRequest,
	) (*models.Payout, bool, error)
}

type PayoutHandler struct {
	service PayoutService
}

func NewPayoutHandler(service PayoutService) *PayoutHandler {
	return &PayoutHandler{service: service}
}

type CreatePayoutRequest struct {
	AmountMinor            int64             `json:"amount_minor" example:"50000"`
	Currency               string            `json:"currency" example:"NGN"`
	DestinationCurrency    string            `json:"destination_currency,omitempty" example:"USDT"`
	DestinationType        string            `json:"destination_type,omitempty" example:"crypto"`
	DestinationAmountMinor int64             `json:"destination_amount_minor,omitempty" example:"5000000"`
	Corridor               string            `json:"corridor,omitempty" example:"GHS_BANK"`
	AccountBank            string            `json:"account_bank" example:"044"`
	AccountNumber          string            `json:"account_number" example:"0123456789"`
	AccountName            string            `json:"account_name" example:"Ada Lovelace"`
	Meta                   map[string]string `json:"meta,omitempty"`
}

type QuotePayoutRequest struct {
	Currency               string `json:"currency,omitempty" example:"NGN"`
	DestinationCurrency    string `json:"destination_currency" example:"USDT"`
	DestinationType        string `json:"destination_type,omitempty" example:"crypto"`
	DestinationAmountMinor int64  `json:"destination_amount_minor" example:"5000000"`
}

// Create godoc
//
// @Summary      Request a payout
// @Description  Creates a payout from the authenticated user's single available base-currency wallet to a fiat bank (same or cross-currency) or an external USDT/USDC wallet. Requires PAYOUTS_ENABLED and a valid PAYMENTS_ENCRYPTION_KEY. The optional corridor defaults to <walletCurrency>_BANK for bank payouts or <walletCurrency>_STABLECOIN for USDT/USDC payouts (for example GHS wallet to NGN bank uses GHS_BANK); if supplied it must be enabled in PAYOUT_CORRIDORS and its prefix must match the wallet currency. For cross-currency fiat or stablecoin payouts supply destination_currency, destination_type and destination_amount_minor; the source debit is quoted from Flutterwave rates/fees. Stablecoin payouts are two-leg durable flows (fiat -> USDT/USDC conversion, then stablecoin payout), with conversion and payout fees recorded explicitly. Funds are reserved in payout_pending before Flutterwave is called; definitive provider failures release the reservation. Beneficiary account numbers/wallet addresses and corridor meta are encrypted at rest and returned masked only. Optional Idempotency-Key replays the same payout (200) and returns 409 on different parameters.
// @Tags         Wallet Withdrawals
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        Idempotency-Key header string false "Optional payout idempotency key"
// @Param        request body CreatePayoutRequest true "Payout destination and amount"
// @Success      201 {object} models.Payout "Payout submitted"
// @Success      200 {object} models.Payout "Existing payout replayed"
// @Failure      400 {object} map[string]string "Invalid request, corridor, or insufficient balance"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      409 {object} map[string]string "Idempotency or state conflict"
// @Failure      502 {object} map[string]string "Payout provider error"
// @Failure      503 {object} map[string]string "Payouts disabled or not configured"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /wallet/withdrawals [post]
func (h *PayoutHandler) Create(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	var request CreatePayoutRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}
	payout, created, err := h.service.CreatePayoutAdvanced(
		c.Request.Context(),
		services.PayoutRequest{
			UserID:                 userID,
			AmountMinor:            request.AmountMinor,
			Currency:               request.Currency,
			DestinationCurrency:    request.DestinationCurrency,
			DestinationType:        request.DestinationType,
			DestinationAmountMinor: request.DestinationAmountMinor,
			Corridor:               request.Corridor,
			AccountBank:            request.AccountBank,
			AccountNumber:          request.AccountNumber,
			AccountName:            request.AccountName,
			Meta:                   request.Meta,
			IdempotencyKey:         c.GetHeader("Idempotency-Key"),
		},
	)
	if err != nil {
		h.writeError(c, userID, err, "create payout")
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	c.JSON(status, payout)
}

// Quote godoc
//
// @Summary      Quote a fiat bank or stablecoin payout
// @Description  Returns an explicit payout quote across currencies. Source wallet currency is the user's single base currency. For cross-currency fiat payouts the quote includes the FX rate and provider fee; for USDT/USDC payouts it includes the conversion amount and both conversion and stablecoin payout fees. Provider fees are explicit and never silently netted from creator earnings or campaign budgets.
// @Tags         Wallet Withdrawals
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        request body QuotePayoutRequest true "Payout destination quote parameters"
// @Success      200 {object} models.PayoutQuote "Payout quote"
// @Failure      400 {object} map[string]string "Invalid request or amount"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      502 {object} map[string]string "Payout provider error"
// @Failure      503 {object} map[string]string "Payouts disabled or not configured"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /wallet/withdrawals/quote [post]
func (h *PayoutHandler) Quote(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	var request QuotePayoutRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}
	quote, err := h.service.QuotePayout(
		c.Request.Context(),
		userID,
		request.Currency,
		request.DestinationCurrency,
		request.DestinationType,
		request.DestinationAmountMinor,
	)
	if err != nil {
		h.writeError(c, userID, err, "quote payout")
		return
	}
	c.JSON(http.StatusOK, quote)
}

// List godoc
//
// @Summary      List own payouts
// @Description  Returns payouts for the authenticated user, newest first. Account numbers are always masked.
// @Tags         Wallet Withdrawals
// @Produce      json
// @Security     BearerAuth
// @Param        limit query int false "Page size (default 20, max 100)"
// @Param        offset query int false "Page offset"
// @Success      200 {object} models.PayoutListResponse "Payouts"
// @Failure      400 {object} map[string]string "Invalid pagination"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /wallet/withdrawals [get]
func (h *PayoutHandler) List(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	limit, offset, ok := parsePaginationQuery(c)
	if !ok {
		return
	}
	response, err := h.service.ListPayouts(c.Request.Context(), userID, limit, offset)
	if err != nil {
		h.writeError(c, userID, err, "list payouts")
		return
	}
	c.JSON(http.StatusOK, response)
}

// Get godoc
//
// @Summary      Get one payout
// @Description  Returns one payout owned by the authenticated user with masked account number, status, provider status, fee, and ledger references.
// @Tags         Wallet Withdrawals
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Payout ID"
// @Success      200 {object} models.Payout "Payout"
// @Failure      400 {object} map[string]string "Invalid payout ID"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      404 {object} map[string]string "Payout not found"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /wallet/withdrawals/{id} [get]
func (h *PayoutHandler) Get(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	payout, err := h.service.GetPayout(c.Request.Context(), userID, c.Param("id"))
	if err != nil {
		h.writeError(c, userID, err, "get payout")
		return
	}
	c.JSON(http.StatusOK, payout)
}

// Refresh godoc
//
// @Summary      Refresh payout status from Flutterwave
// @Description  Manual on-demand reconciliation fallback: verifies a processing payout with Flutterwave Transfers and applies completion (with explicit provider fee expense) or failure (releasing reserved funds back to the user's available wallet). Payouts normally update automatically from transfer.completed webhooks and the worker reconciliation sweep. Paid payouts return unchanged; failed payouts retry any missing reservation release.
// @Tags         Wallet Withdrawals
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Payout ID"
// @Success      200 {object} models.Payout "Payout"
// @Failure      400 {object} map[string]string "Invalid payout ID"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      404 {object} map[string]string "Payout not found"
// @Failure      409 {object} map[string]string "Payout cannot be refreshed in its current state"
// @Failure      502 {object} map[string]string "Payout provider error"
// @Failure      503 {object} map[string]string "Payouts not configured"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /wallet/withdrawals/{id}/refresh [post]
func (h *PayoutHandler) Refresh(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	payout, err := h.service.RefreshPayout(c.Request.Context(), userID, c.Param("id"))
	if err != nil {
		h.writeError(c, userID, err, "refresh payout")
		return
	}
	c.JSON(http.StatusOK, payout)
}

// AdminList godoc
//
// @Summary      List all payouts (admin)
// @Description  Admin-only paginated payout list, optionally filtered by status.
// @Tags         Admin Payouts
// @Produce      json
// @Security     BearerAuth
// @Param        status query string false "Filter by payout status (pending, processing, paid, failed, cancelled)"
// @Param        limit query int false "Page size (default 20, max 100)"
// @Param        offset query int false "Page offset"
// @Success      200 {object} models.PayoutListResponse "Payouts"
// @Failure      400 {object} map[string]string "Invalid filter or pagination"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      403 {object} map[string]string "Admin only"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /admin/payouts [get]
func (h *PayoutHandler) AdminList(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	limit, offset, ok := parsePaginationQuery(c)
	if !ok {
		return
	}
	response, err := h.service.AdminListPayouts(
		c.Request.Context(),
		c.Query("status"),
		limit,
		offset,
	)
	if err != nil {
		h.writeError(c, userID, err, "admin list payouts")
		return
	}
	c.JSON(http.StatusOK, response)
}

// AdminRefresh godoc
//
// @Summary      Refresh any payout status (admin)
// @Description  Admin-only manual payout verification/reconciliation against Flutterwave Transfers. Automatic transfer.completed webhooks and the worker sweep normally update processing payouts without this call.
// @Tags         Admin Payouts
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Payout ID"
// @Success      200 {object} models.Payout "Payout"
// @Failure      400 {object} map[string]string "Invalid payout ID"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      403 {object} map[string]string "Admin only"
// @Failure      404 {object} map[string]string "Payout not found"
// @Failure      409 {object} map[string]string "Payout cannot be refreshed"
// @Failure      502 {object} map[string]string "Payout provider error"
// @Failure      503 {object} map[string]string "Payouts not configured"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /admin/payouts/{id}/refresh [post]
func (h *PayoutHandler) AdminRefresh(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	payout, err := h.service.AdminRefreshPayout(c.Request.Context(), c.Param("id"))
	if err != nil {
		h.writeError(c, userID, err, "admin refresh payout")
		return
	}
	c.JSON(http.StatusOK, payout)
}

func (h *PayoutHandler) writeError(
	c *gin.Context,
	userID string,
	err error,
	operation string,
) {
	switch {
	case errors.Is(err, services.ErrPayoutsDisabled):
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Payouts are disabled"})
	case errors.Is(err, services.ErrPayoutsNotConfigured):
		slog.Error("Failed to "+operation, "user_id", userID, "error", err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Payouts are unavailable"})
	case errors.Is(err, services.ErrPayoutInvalidUserID):
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
	case errors.Is(err, services.ErrPayoutInvalidID):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid payout id"})
	case errors.Is(err, services.ErrPayoutNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "Payout not found"})
	case errors.Is(err, services.ErrPayoutInvalidAmount):
		c.JSON(http.StatusBadRequest, gin.H{
			"error": fmt.Sprintf(
				"amount_minor must be between %d and %d",
				services.PayoutMinAmountMinor,
				services.PayoutMaxAmountMinor,
			),
		})
	case errors.Is(err, services.ErrPayoutInvalidCurrency):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Currency must match your wallet currency"})
	case errors.Is(err, services.ErrPayoutInvalidDestinationCurrency):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Destination currency is not supported"})
	case errors.Is(err, services.ErrPayoutInvalidDestinationType):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Destination type is not supported for this currency"})
	case errors.Is(err, services.ErrPayoutInvalidDestinationAmount):
		c.JSON(http.StatusBadRequest, gin.H{"error": "destination_amount_minor is required for cross-currency and stablecoin payouts"})
	case errors.Is(err, services.ErrPayoutCorridorNotAllowed):
		var corridorErr *services.PayoutCorridorError
		if errors.As(err, &corridorErr) {
			message := "Payout corridor is not enabled"
			if corridorErr.Required != "" {
				message = fmt.Sprintf("Payout corridor %s is not enabled", corridorErr.Required)
			}
			if len(corridorErr.Allowed) > 0 {
				message += "; allowed corridors: " + strings.Join(corridorErr.Allowed, ", ")
			}
			response := gin.H{"error": message}
			if corridorErr.Required != "" {
				response["required_corridor"] = corridorErr.Required
			}
			if len(corridorErr.Allowed) > 0 {
				response["allowed_corridors"] = corridorErr.Allowed
			}
			c.JSON(http.StatusBadRequest, response)
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "Payout corridor is not enabled"})
	case errors.Is(err, services.ErrPayoutStablecoinDisabled):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Stablecoin payouts are disabled"})
	case errors.Is(err, services.ErrPayoutInvalidBankCode):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid account_bank"})
	case errors.Is(err, services.ErrPayoutInvalidAccountNumber):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid account_number"})
	case errors.Is(err, services.ErrPayoutInvalidAccountName):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid account_name"})
	case errors.Is(err, services.ErrPayoutInvalidMeta):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid payout beneficiary meta"})
	case errors.Is(err, services.ErrPayoutInvalidIdempotency):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Idempotency-Key is invalid"})
	case errors.Is(err, services.ErrPayoutIdempotencyConflict):
		c.JSON(http.StatusConflict, gin.H{"error": "Idempotency-Key was already used with different payout parameters"})
	case errors.Is(err, services.ErrPayoutInsufficientFunds):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Insufficient available wallet balance"})
	case errors.Is(err, services.ErrPayoutProviderFailed):
		slog.Error("Failed to "+operation, "user_id", userID, "error", err)
		c.JSON(http.StatusBadGateway, gin.H{"error": "Could not initiate payout"})
	case errors.Is(err, services.ErrPayoutInvalidProviderReply):
		slog.Error("Failed to "+operation, "user_id", userID, "error", err)
		c.JSON(http.StatusBadGateway, gin.H{"error": "Payout provider returned an invalid response"})
	case errors.Is(err, services.ErrPayoutStateConflict):
		c.JSON(http.StatusConflict, gin.H{"error": "Payout state does not allow this operation"})
	default:
		slog.Error("Failed to "+operation, "user_id", userID, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Something went wrong"})
	}
}
