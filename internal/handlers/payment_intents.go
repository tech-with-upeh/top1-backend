package handlers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"top1/internal/models"
	"top1/internal/services"

	"github.com/gin-gonic/gin"
)

type PaymentIntentService interface {
	CreatePaymentIntent(
		ctx context.Context,
		userID string,
		amountMinor int64,
		currency string,
		idempotencyKey string,
	) (*models.PaymentIntent, bool, error)
	InitializePaymentCheckout(
		ctx context.Context,
		userID string,
		intentID string,
	) (*models.PaymentIntent, error)
	GetPaymentIntent(
		ctx context.Context,
		userID string,
		intentID string,
	) (*models.PaymentIntent, error)
	ListPaymentIntents(
		ctx context.Context,
		userID string,
		limit int,
		offset int,
	) (*models.PaymentIntentListResponse, error)
}

type PaymentIntentHandler struct {
	service PaymentIntentService
}

func NewPaymentIntentHandler(service PaymentIntentService) *PaymentIntentHandler {
	return &PaymentIntentHandler{service: service}
}

type CreatePaymentIntentRequest struct {
	AmountMinor int64  `json:"amount_minor" example:"10000"`
	Currency    string `json:"currency" example:"NGN"`
}

// Create godoc
//
// @Summary      Create a wallet top-up payment intent
// @Description  Creates a server-authoritative pending payment intent for wallet funding in minor units (100 to 1000000000) in the authenticated user's single nationality-based base currency. No provider call is made here; call POST /wallet/payment-intents/{id}/checkout to get the Flutterwave checkout link. Supplying the same Idempotency-Key with identical amount/currency returns the existing intent with 200; reusing it with different parameters returns 409.
// @Tags         Wallet Deposits
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        Idempotency-Key header string false "Optional per-user idempotency key (1-128 printable ASCII characters)"
// @Param        request body CreatePaymentIntentRequest true "Top-up amount and currency"
// @Success      201 {object} models.PaymentIntent "Payment intent created"
// @Success      200 {object} models.PaymentIntent "Existing payment intent replayed for the same idempotency key"
// @Failure      400 {object} map[string]string "Invalid amount, currency, idempotency key, or request body"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      409 {object} map[string]string "Idempotency-Key reused with different parameters"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /wallet/deposits/payment-intents [post]
func (h *PaymentIntentHandler) Create(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	var request CreatePaymentIntentRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}

	intent, created, err := h.service.CreatePaymentIntent(
		c.Request.Context(),
		userID,
		request.AmountMinor,
		request.Currency,
		c.GetHeader("Idempotency-Key"),
	)
	if err != nil {
		h.writeError(c, userID, err, "create payment intent")
		return
	}

	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	c.JSON(status, intent)
}

// InitializeCheckout godoc
//
// @Summary      Initialize or reuse Flutterwave checkout for a payment intent
// @Description  Creates a Flutterwave Standard Checkout hosted link for the authenticated user's pending payment intent and stores it on the intent. Repeating the call returns the same stored link without another provider call. Concurrent initialization returns 409; succeeded/failed/cancelled/expired intents are not payable.
// @Tags         Wallet Deposits
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Payment intent ID"
// @Success      200 {object} models.PaymentIntent "Payment intent with checkout_url"
// @Failure      400 {object} map[string]string "Invalid payment intent ID"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      404 {object} map[string]string "Payment intent not found"
// @Failure      409 {object} map[string]string "Not payable or initialization already in progress"
// @Failure      502 {object} map[string]string "Checkout provider unavailable"
// @Failure      503 {object} map[string]string "Checkout not configured"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /wallet/deposits/payment-intents/{id}/checkout [post]
func (h *PaymentIntentHandler) InitializeCheckout(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	intent, err := h.service.InitializePaymentCheckout(
		c.Request.Context(),
		userID,
		c.Param("id"),
	)
	if err != nil {
		h.writeError(c, userID, err, "initialize payment checkout")
		return
	}

	c.JSON(http.StatusOK, intent)
}

// List godoc
//
// @Summary      List wallet top-up payment intents
// @Description  Returns the authenticated user's fiat wallet top-up payment intents, newest first, within the deposits section of the wallet API.
// @Tags         Wallet Deposits
// @Produce      json
// @Security     BearerAuth
// @Param        limit query int false "Page size (default 20, max 100)"
// @Param        offset query int false "Page offset"
// @Success      200 {object} models.PaymentIntentListResponse "Payment intents"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /wallet/deposits/payment-intents [get]
func (h *PaymentIntentHandler) List(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	limit, offset, ok := parsePaginationQuery(c)
	if !ok {
		return
	}
	response, err := h.service.ListPaymentIntents(
		c.Request.Context(),
		userID,
		limit,
		offset,
	)
	if err != nil {
		h.writeError(c, userID, err, "list payment intents")
		return
	}
	c.JSON(http.StatusOK, response)
}

// Get godoc
//
// @Summary      Get a wallet payment intent
// @Description  Returns one payment intent owned by the authenticated user, including status, provider transaction details when available, and the stored checkout_url. Use this endpoint to poll for webhook-verified completion.
// @Tags         Wallet Deposits
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Payment intent ID"
// @Success      200 {object} models.PaymentIntent "Payment intent"
// @Failure      400 {object} map[string]string "Invalid payment intent ID"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      404 {object} map[string]string "Payment intent not found"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /wallet/deposits/payment-intents/{id} [get]
func (h *PaymentIntentHandler) Get(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	intent, err := h.service.GetPaymentIntent(
		c.Request.Context(),
		userID,
		c.Param("id"),
	)
	if err != nil {
		h.writeError(c, userID, err, "get payment intent")
		return
	}

	c.JSON(http.StatusOK, intent)
}

func (h *PaymentIntentHandler) writeError(
	c *gin.Context,
	userID string,
	err error,
	operation string,
) {
	switch {
	case errors.Is(err, services.ErrPaymentIntentInvalidUserID):
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
	case errors.Is(err, services.ErrPaymentIntentInvalidID):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid payment intent id"})
	case errors.Is(err, services.ErrPaymentIntentNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "Payment intent not found"})
	case errors.Is(err, services.ErrPaymentIntentInvalidAmount):
		c.JSON(http.StatusBadRequest, gin.H{
			"error": fmt.Sprintf(
				"amount_minor must be between %d and %d",
				services.PaymentIntentMinAmountMinor,
				services.PaymentIntentMaxAmountMinor,
			),
		})
	case errors.Is(err, services.ErrPaymentIntentUnsupportedCurrency):
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Top-up currency must match your wallet base currency",
		})
	case errors.Is(err, services.ErrPaymentIntentInvalidIdempotency):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Idempotency-Key is invalid"})
	case errors.Is(err, services.ErrPaymentIntentIdempotencyConflict):
		c.JSON(http.StatusConflict, gin.H{
			"error": "Idempotency-Key was already used with different payment parameters",
		})
	case errors.Is(err, services.ErrPaymentIntentNotPayable):
		c.JSON(http.StatusConflict, gin.H{"error": "Payment intent is not payable"})
	case errors.Is(err, services.ErrPaymentIntentCheckoutInProgress):
		c.JSON(http.StatusConflict, gin.H{
			"error": "Payment checkout initialization is already in progress",
		})
	case errors.Is(err, services.ErrPaymentIntentCheckoutNotConfigured):
		slog.Error("Failed to "+operation,
			"user_id", userID,
			"error", err,
		)
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": "Payment checkout is unavailable",
		})
	case errors.Is(err, services.ErrPaymentIntentCheckoutProviderFailed):
		slog.Error("Failed to "+operation,
			"user_id", userID,
			"error", err,
		)
		c.JSON(http.StatusBadGateway, gin.H{
			"error": "Could not initialize payment checkout",
		})
	default:
		slog.Error("Failed to "+operation,
			"user_id", userID,
			"error", err,
		)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Something went wrong"})
	}
}
