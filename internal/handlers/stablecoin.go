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

type StablecoinService interface {
	GetDepositConfig(ctx context.Context, userID string) (*models.StablecoinDepositConfig, error)
	CreateCryptoDeposit(
		ctx context.Context,
		userID string,
		coin string,
		network string,
		txHash string,
		amountMinor int64,
	) (*models.CryptoDeposit, bool, error)
	ListCryptoDeposits(
		ctx context.Context,
		userID string,
		limit int,
		offset int,
	) (*models.CryptoDepositListResponse, error)
	GetCryptoDeposit(ctx context.Context, userID string, depositID string) (*models.CryptoDeposit, error)
	ListConversions(
		ctx context.Context,
		userID string,
		limit int,
		offset int,
	) (*models.WalletConversionListResponse, error)
	GetConversion(ctx context.Context, userID string, conversionID string) (*models.WalletConversion, error)
	RefreshConversion(ctx context.Context, userID string, conversionID string) (*models.WalletConversion, error)
}

type StablecoinHandler struct {
	service StablecoinService
}

func NewStablecoinHandler(service StablecoinService) *StablecoinHandler {
	return &StablecoinHandler{service: service}
}

type CreateCryptoDepositRequest struct {
	Coin        string `json:"coin" example:"USDT"`
	Network     string `json:"network" example:"POLYGON"`
	TxHash      string `json:"tx_hash" example:"0x..." binding:"required"`
	AmountMinor *int64 `json:"amount_minor,omitempty" example:"5000000"`
}

// GetDepositAddresses godoc
//
// @Summary      Get USDT/USDC deposit addresses
// @Description  Returns merchant-level Flutterwave inbound USDT/USDC deposit addresses for the authenticated user's convertible base fiat currency. Top1 verifies external crypto deposits by transaction hash against Flutterwave's wallet statement and converts the stablecoin into the user's single base-currency wallet.
// @Tags         Wallet Deposits
// @Produce      json
// @Security     BearerAuth
// @Success      200 {object} models.StablecoinDepositConfig "Stablecoin deposit configuration"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      502 {object} map[string]string "Stablecoin provider error"
// @Failure      503 {object} map[string]string "Stablecoin provider not configured"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /wallet/deposits/crypto-addresses [get]
func (h *StablecoinHandler) GetDepositAddresses(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	response, err := h.service.GetDepositConfig(c.Request.Context(), userID)
	if err != nil {
		h.writeError(c, userID, err, "get crypto deposit addresses")
		return
	}
	c.JSON(http.StatusOK, response)
}

// CreateCryptoDeposit godoc
//
// @Summary      Verify and credit an external USDT/USDC deposit
// @Description  Verifies a USDT/USDC external wallet transfer using Flutterwave's merchant wallet statement by tx_hash, records the deposit idempotently, and starts an automatic stablecoin -> base fiat conversion. Only USDT and USDC are supported; RLUSD and native SOL are excluded.
// @Tags         Wallet Deposits
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        request body CreateCryptoDepositRequest true "External stablecoin deposit proof"
// @Success      201 {object} models.CryptoDeposit "Deposit verified and conversion started"
// @Success      200 {object} models.CryptoDeposit "Existing deposit replayed"
// @Failure      400 {object} map[string]string "Invalid coin, network, tx hash, amount, or unverified deposit"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      409 {object} map[string]string "Deposit already claimed"
// @Failure      400 {object} map[string]string "Invalid or too small deposit"
// @Failure      502 {object} map[string]string "Stablecoin provider error"
// @Failure      503 {object} map[string]string "Stablecoin funding disabled or not configured"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /wallet/deposits/crypto [post]
func (h *StablecoinHandler) CreateCryptoDeposit(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	var request CreateCryptoDepositRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}
	amountMinor := int64(0)
	if request.AmountMinor != nil {
		amountMinor = *request.AmountMinor
	}
	deposit, created, err := h.service.CreateCryptoDeposit(
		c.Request.Context(),
		userID,
		request.Coin,
		request.Network,
		request.TxHash,
		amountMinor,
	)
	if err != nil {
		h.writeError(c, userID, err, "create crypto deposit")
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	c.JSON(status, deposit)
}

// ListCryptoDeposits godoc
//
// @Summary      List external USDT/USDC deposits
// @Description  Returns verified external crypto deposits for the authenticated user, newest first, with their conversion status.
// @Tags         Wallet Deposits
// @Produce      json
// @Security     BearerAuth
// @Param        limit query int false "Page size (default 20, max 100)"
// @Param        offset query int false "Page offset"
// @Success      200 {object} models.CryptoDepositListResponse "Crypto deposits"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /wallet/deposits/crypto [get]
func (h *StablecoinHandler) ListCryptoDeposits(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	limit, offset, ok := parsePaginationQuery(c)
	if !ok {
		return
	}
	response, err := h.service.ListCryptoDeposits(c.Request.Context(), userID, limit, offset)
	if err != nil {
		h.writeError(c, userID, err, "list crypto deposits")
		return
	}
	c.JSON(http.StatusOK, response)
}

// GetCryptoDeposit godoc
//
// @Summary      Get one external USDT/USDC deposit
// @Description  Returns one crypto deposit owned by the authenticated user with its conversion details.
// @Tags         Wallet Deposits
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Crypto deposit ID"
// @Success      200 {object} models.CryptoDeposit "Crypto deposit"
// @Failure      400 {object} map[string]string "Invalid deposit ID"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      404 {object} map[string]string "Deposit not found"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /wallet/deposits/crypto/{id} [get]
func (h *StablecoinHandler) GetCryptoDeposit(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	deposit, err := h.service.GetCryptoDeposit(c.Request.Context(), userID, c.Param("id"))
	if err != nil {
		h.writeError(c, userID, err, "get crypto deposit")
		return
	}
	c.JSON(http.StatusOK, deposit)
}

// ListConversions godoc
//
// @Summary      List wallet conversions
// @Description  Returns durable fiat <-> USDT/USDC conversions for the authenticated user, including explicit provider fees.
// @Tags         Wallet Deposits
// @Produce      json
// @Security     BearerAuth
// @Param        limit query int false "Page size (default 20, max 100)"
// @Param        offset query int false "Page offset"
// @Success      200 {object} models.WalletConversionListResponse "Wallet conversions"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /wallet/deposits/conversions [get]
func (h *StablecoinHandler) ListConversions(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	limit, offset, ok := parsePaginationQuery(c)
	if !ok {
		return
	}
	response, err := h.service.ListConversions(c.Request.Context(), userID, limit, offset)
	if err != nil {
		h.writeError(c, userID, err, "list conversions")
		return
	}
	c.JSON(http.StatusOK, response)
}

// GetConversion godoc
//
// @Summary      Get one wallet conversion
// @Description  Returns one wallet conversion owned by the authenticated user with source/destination amounts and explicit fees.
// @Tags         Wallet Deposits
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Conversion ID"
// @Success      200 {object} models.WalletConversion "Wallet conversion"
// @Failure      400 {object} map[string]string "Invalid conversion ID"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      404 {object} map[string]string "Conversion not found"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /wallet/deposits/conversions/{id} [get]
func (h *StablecoinHandler) GetConversion(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	conversion, err := h.service.GetConversion(c.Request.Context(), userID, c.Param("id"))
	if err != nil {
		h.writeError(c, userID, err, "get conversion")
		return
	}
	c.JSON(http.StatusOK, conversion)
}

// RefreshConversion godoc
//
// @Summary      Refresh a wallet conversion
// @Description  Manual reconciliation fallback that verifies a processing conversion with Flutterwave and completes/credits or fails the linked crypto deposit.
// @Tags         Wallet Deposits
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Conversion ID"
// @Success      200 {object} models.WalletConversion "Wallet conversion"
// @Failure      400 {object} map[string]string "Invalid conversion ID"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      404 {object} map[string]string "Conversion not found"
// @Failure      409 {object} map[string]string "Conversion cannot be refreshed in its current state"
// @Failure      502 {object} map[string]string "Provider error"
// @Failure      503 {object} map[string]string "Provider not configured"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /wallet/deposits/conversions/{id}/refresh [post]
func (h *StablecoinHandler) RefreshConversion(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	conversion, err := h.service.RefreshConversion(c.Request.Context(), userID, c.Param("id"))
	if err != nil {
		h.writeError(c, userID, err, "refresh conversion")
		return
	}
	c.JSON(http.StatusOK, conversion)
}

func (h *StablecoinHandler) writeError(
	c *gin.Context,
	userID string,
	err error,
	operation string,
) {
	switch {
	case errors.Is(err, services.ErrStablecoinInvalidUserID):
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
	case errors.Is(err, services.ErrStablecoinInvalidDepositID):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid crypto deposit id"})
	case errors.Is(err, services.ErrStablecoinInvalidConversionID):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid conversion id"})
	case errors.Is(err, services.ErrStablecoinInvalidCoin):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Only USDT and USDC deposits are supported"})
	case errors.Is(err, services.ErrStablecoinInvalidNetwork):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Unsupported stablecoin network for this coin"})
	case errors.Is(err, services.ErrStablecoinInvalidTxHash):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid crypto transaction hash"})
	case errors.Is(err, services.ErrStablecoinInvalidAmount):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid stablecoin amount"})
	case errors.Is(err, services.ErrStablecoinUnsupportedCurrency):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Stablecoin conversion is not supported for this wallet currency"})
	case errors.Is(err, services.ErrStablecoinDepositNotVerified):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Deposit transaction was not found in the verified wallet statement"})
	case errors.Is(err, services.ErrStablecoinDepositAmountMismatch):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Deposit amount does not match the verified wallet statement"})
	case errors.Is(err, services.ErrStablecoinDepositDuplicate):
		c.JSON(http.StatusConflict, gin.H{"error": "Crypto deposit transaction has already been claimed"})
	case errors.Is(err, services.ErrStablecoinDepositNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "Crypto deposit not found"})
	case errors.Is(err, services.ErrStablecoinConversionNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "Conversion not found"})
	case errors.Is(err, services.ErrStablecoinStateConflict):
		c.JSON(http.StatusConflict, gin.H{"error": "Conversion state does not allow this operation"})
	case errors.Is(err, services.ErrStablecoinFundingDisabled):
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Stablecoin funding is disabled"})
	case errors.Is(err, services.ErrStablecoinServiceNotConfigured):
		slog.Error("Failed to "+operation, "user_id", userID, "error", err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Stablecoin funding is unavailable"})
	case errors.Is(err, services.ErrStablecoinProviderFailed):
		slog.Error("Failed to "+operation, "user_id", userID, "error", err)
		c.JSON(http.StatusBadGateway, gin.H{"error": "Stablecoin provider is unavailable"})
	case errors.Is(err, services.ErrStablecoinInvalidProviderReply):
		slog.Error("Failed to "+operation, "user_id", userID, "error", err)
		c.JSON(http.StatusBadGateway, gin.H{"error": "Stablecoin provider returned an invalid response"})
	default:
		slog.Error("Failed to "+operation, "user_id", userID, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Something went wrong"})
	}
}
