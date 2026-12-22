package handlers

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	_ "top1/internal/models"
	"top1/internal/services"

	"github.com/gin-gonic/gin"
)

type WalletHandler struct {
	ledgerService *services.LedgerService
}

func NewWalletHandler(ledgerService *services.LedgerService) *WalletHandler {
	return &WalletHandler{ledgerService: ledgerService}
}

// GetWallets godoc
//
// @Summary      Get wallet balances
// @Description  Wallet core endpoint: returns the authenticated user's single nationality-based base-currency wallet with pending, available and total balances in minor units. Missing wallets are lazily created for accounts that predate the ledger.
// @Tags         Wallet Core
// @Produce      json
// @Security     BearerAuth
// @Success      200 {object} models.WalletListResponse "Wallet balances"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /wallet [get]
func (h *WalletHandler) GetWallets(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	wallets, err := h.ledgerService.WalletSummaries(c.Request.Context(), userID)
	if err != nil {
		if errors.Is(err, services.ErrLedgerInvalidUserID) {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
			return
		}
		slog.Error("wallet.get_failed", "user_id", userID, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Something went wrong"})
		return
	}

	c.JSON(http.StatusOK, wallets)
}

// GetTransaction godoc
//
// @Summary      Get a wallet ledger transaction
// @Description  Returns one owner-visible ledger transaction with settlement status, payment method, provider references, safe metadata and wallet ledger entries.
// @Tags         Wallet Core
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Ledger transaction ID"
// @Success      200 {object} models.WalletTransactionDetail "Wallet transaction detail"
// @Failure      400 {object} map[string]string "Invalid transaction ID"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      404 {object} map[string]string "Transaction not found"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /wallet/transactions/{id} [get]
func (h *WalletHandler) GetTransaction(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	detail, err := h.ledgerService.WalletTransaction(
		c.Request.Context(),
		userID,
		c.Param("id"),
	)
	if err != nil {
		h.writeTransactionError(c, userID, err, "get wallet transaction")
		return
	}
	c.JSON(http.StatusOK, detail)
}

// GetTransactionReceipt godoc
//
// @Summary      Get a wallet transaction receipt
// @Description  Returns a printable receipt for one owner-visible ledger transaction. Defaults to JSON; pass ?format=pdf or Accept: application/pdf for a PDF document.
// @Tags         Wallet Core
// @Produce      json
// @Produce      application/pdf
// @Security     BearerAuth
// @Param        id path string true "Ledger transaction ID"
// @Param        format query string false "Receipt format: json (default) or pdf"
// @Success      200 {object} models.WalletReceipt "JSON receipt"
// @Success      200 {file} file "PDF receipt"
// @Failure      400 {object} map[string]string "Invalid transaction ID or format"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      404 {object} map[string]string "Transaction not found"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /wallet/transactions/{id}/receipt [get]
func (h *WalletHandler) GetTransactionReceipt(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	format := strings.ToLower(strings.TrimSpace(c.Query("format")))
	if format == "" {
		if strings.Contains(strings.ToLower(c.GetHeader("Accept")), "application/pdf") {
			format = "pdf"
		} else {
			format = "json"
		}
	}
	switch format {
	case "json":
		receipt, err := h.ledgerService.WalletReceipt(
			c.Request.Context(),
			userID,
			c.Param("id"),
		)
		if err != nil {
			h.writeTransactionError(c, userID, err, "get wallet receipt")
			return
		}
		c.JSON(http.StatusOK, receipt)
	case "pdf":
		pdf, filename, err := h.ledgerService.WalletReceiptPDF(
			c.Request.Context(),
			userID,
			c.Param("id"),
		)
		if err != nil {
			h.writeTransactionError(c, userID, err, "get wallet receipt pdf")
			return
		}
		c.Header("Content-Disposition", fmt.Sprintf(`inline; filename="%s"`, filename))
		c.Data(http.StatusOK, "application/pdf", pdf)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid receipt format; use json or pdf"})
	}
}

func (h *WalletHandler) writeTransactionError(
	c *gin.Context,
	userID string,
	err error,
	operation string,
) {
	switch {
	case errors.Is(err, services.ErrLedgerInvalidUserID):
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
	case errors.Is(err, services.ErrLedgerInvalidTransactionID):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid transaction id"})
	case errors.Is(err, services.ErrLedgerTransactionNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "Transaction not found"})
	default:
		slog.Error(operation+"_failed", "user_id", userID, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Something went wrong"})
	}
}

// ListTransactions godoc
//
// @Summary      List wallet ledger entries
// @Description  Returns ledger entries affecting the authenticated user's wallet accounts, newest first. Optionally filter by currency.
// @Tags         Wallet Core
// @Produce      json
// @Security     BearerAuth
// @Param        currency query string false "Filter by supported currency code (e.g. NGN or USD)"
// @Param        limit query int false "Page size (default 20, max 100)"
// @Param        offset query int false "Page offset"
// @Success      200 {object} models.WalletTransactionsResponse "Wallet ledger entries"
// @Failure      400 {object} map[string]string "Invalid query"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /wallet/transactions [get]
func (h *WalletHandler) ListTransactions(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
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

	response, err := h.ledgerService.WalletTransactions(
		c.Request.Context(),
		userID,
		c.Query("currency"),
		limit,
		offset,
	)
	if err != nil {
		switch {
		case errors.Is(err, services.ErrLedgerInvalidUserID):
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		case errors.Is(err, services.ErrLedgerInvalidCurrency):
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid currency"})
		default:
			slog.Error("wallet.transactions_failed", "user_id", userID, "error", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Something went wrong"})
		}
		return
	}

	c.JSON(http.StatusOK, response)
}
