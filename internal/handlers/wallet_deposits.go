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

type WalletDepositReader interface {
	ListDeposits(
		ctx context.Context,
		userID string,
		limit int,
		offset int,
	) (*models.WalletDepositListResponse, error)
}

type WalletDepositHandler struct {
	service WalletDepositReader
}

func NewWalletDepositHandler(service WalletDepositReader) *WalletDepositHandler {
	return &WalletDepositHandler{service: service}
}

// List godoc
//
// @Summary      List all wallet deposits
// @Description  Unified deposits feed for the authenticated user, newest first, merging fiat top-up payment intents, NGN virtual-account bank deposits, and external USDT/USDC deposits. Cursor/offset pagination applies to the merged feed.
// @Tags         Wallet Deposits
// @Produce      json
// @Security     BearerAuth
// @Param        limit query int false "Page size (default 20, max 100)"
// @Param        offset query int false "Page offset"
// @Success      200 {object} models.WalletDepositListResponse "Unified wallet deposits"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /wallet/deposits [get]
func (h *WalletDepositHandler) List(c *gin.Context) {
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
		if errors.Is(err, services.ErrWalletDepositInvalidUserID) {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
			return
		}
		slog.Error("wallet.deposits_failed", "user_id", userID, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Something went wrong"})
		return
	}
	c.JSON(http.StatusOK, response)
}
