package handlers

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"top1/internal/models"
	"top1/internal/services"

	"github.com/gin-gonic/gin"
)

type VirtualAccountService interface {
	ProvisionVirtualAccount(
		ctx context.Context,
		userID string,
		bvn string,
		nin string,
	) (*models.FlutterwaveVirtualAccount, bool, error)
	GetVirtualAccount(
		ctx context.Context,
		userID string,
	) (*models.FlutterwaveVirtualAccount, error)
	ListDeposits(
		ctx context.Context,
		userID string,
		limit int,
		offset int,
	) (*models.FlutterwaveVirtualAccountDepositListResponse, error)
}

type VirtualAccountHandler struct {
	service VirtualAccountService
}

func NewVirtualAccountHandler(service VirtualAccountService) *VirtualAccountHandler {
	return &VirtualAccountHandler{service: service}
}

type ProvisionVirtualAccountRequest struct {
	BVN string `json:"bvn" example:"12345678901"`
	NIN string `json:"nin" example:"12345678901"`
}

// Provision godoc
//
// @Summary      Set up optional NGN bank-transfer funding
// @Description  Opt-in endpoint for bank-transfer funding. Returns the authenticated user's existing active NGN static virtual account with 200 without asking for identity again (empty body is allowed when an account already exists), or provisions one with Flutterwave. Exactly one of BVN or NIN is required on first provisioning; the identity number is encrypted at rest and never returned. Users who skip this endpoint keep their normal ledger wallets and have no virtual-account row.
// @Tags         Wallet Deposits
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        request body ProvisionVirtualAccountRequest false "Exactly one of BVN or NIN is required on first provisioning; omit when an active account already exists"
// @Success      200 {object} models.FlutterwaveVirtualAccount "Existing virtual account"
// @Success      201 {object} models.FlutterwaveVirtualAccount "Virtual account provisioned"
// @Failure      400 {object} map[string]string "Invalid request or missing/invalid identity"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      409 {object} map[string]string "Provisioning already in progress"
// @Failure      502 {object} map[string]string "Virtual account provider unavailable"
// @Failure      503 {object} map[string]string "Virtual account provisioning is not configured"
// @Router       /wallet/deposits/virtual-account [post]
func (h *VirtualAccountHandler) Provision(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	var request ProvisionVirtualAccountRequest
	// An empty body is allowed so an already-active account can be reused
	// without resubmitting identity. First-time provisioning validates identity
	// in the service.
	if err := c.ShouldBindJSON(&request); err != nil && !errors.Is(err, io.EOF) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}

	account, created, err := h.service.ProvisionVirtualAccount(
		c.Request.Context(),
		userID,
		request.BVN,
		request.NIN,
	)
	if err != nil {
		h.writeError(c, userID, err, "provision virtual account")
		return
	}

	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	c.JSON(status, account)
}

// Get godoc
//
// @Summary      Get optional NGN static virtual account
// @Description  Returns the authenticated user's recorded NGN static virtual account. Returns 404 when the user has not opted in to bank-transfer funding; wallet ledger routes remain fully usable without one. Identity numbers are never included.
// @Tags         Wallet Deposits
// @Produce      json
// @Security     BearerAuth
// @Success      200 {object} models.FlutterwaveVirtualAccount "Virtual account"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      404 {object} map[string]string "Virtual account not found"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /wallet/deposits/virtual-account [get]
func (h *VirtualAccountHandler) Get(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	account, err := h.service.GetVirtualAccount(c.Request.Context(), userID)
	if err != nil {
		h.writeError(c, userID, err, "get virtual account")
		return
	}

	c.JSON(http.StatusOK, account)
}

// ListDeposits godoc
//
// @Summary      List NGN virtual-account deposits
// @Description  Returns verified bank-transfer deposits credited through the authenticated user's NGN static virtual account, newest first.
// @Tags         Wallet Deposits
// @Produce      json
// @Security     BearerAuth
// @Param        limit query int false "Page size (default 20, max 100)"
// @Param        offset query int false "Page offset"
// @Success      200 {object} models.FlutterwaveVirtualAccountDepositListResponse "Virtual account deposits"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /wallet/deposits/virtual-account/deposits [get]
func (h *VirtualAccountHandler) ListDeposits(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	limit, offset, ok := parsePaginationQuery(c)
	if !ok {
		return
	}
	response, err := h.service.ListDeposits(
		c.Request.Context(),
		userID,
		limit,
		offset,
	)
	if err != nil {
		h.writeError(c, userID, err, "list virtual account deposits")
		return
	}
	c.JSON(http.StatusOK, response)
}

func (h *VirtualAccountHandler) writeError(
	c *gin.Context,
	userID string,
	err error,
	operation string,
) {
	switch {
	case errors.Is(err, services.ErrVirtualAccountInvalidUserID):
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
	case errors.Is(err, services.ErrVirtualAccountUnsupportedCurrency):
		c.JSON(http.StatusConflict, gin.H{
			"error": "Virtual accounts are only available for NGN wallets",
		})
	case errors.Is(err, services.ErrVirtualAccountInvalidIdentity):
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Provide exactly one valid 11-digit BVN or NIN to set up bank-transfer funding",
		})
	case errors.Is(err, services.ErrVirtualAccountNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "Virtual account not found"})
	case errors.Is(err, services.ErrVirtualAccountProvisioning):
		c.JSON(http.StatusConflict, gin.H{
			"error": "Virtual account provisioning is already in progress",
		})
	case errors.Is(err, services.ErrVirtualAccountNotConfigured):
		slog.Error("Failed to "+operation,
			"user_id", userID,
			"error", err,
		)
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": "Virtual account provisioning is unavailable",
		})
	case errors.Is(err, services.ErrVirtualAccountProviderFailed):
		slog.Error("Failed to "+operation,
			"user_id", userID,
			"error", err,
		)
		c.JSON(http.StatusBadGateway, gin.H{
			"error": "Could not provision virtual account",
		})
	default:
		slog.Error("Failed to "+operation,
			"user_id", userID,
			"error", err,
		)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Something went wrong"})
	}
}
