package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
	"uuid"

	"top1/internal/config"
	"top1/internal/middleware"
	"top1/internal/models"
	"top1/internal/repo"
	"top1/internal/services"
	"top1/internal/utils"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestIntegrationWalletRoutes(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping wallet route integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect test database: %v", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("ping test database: %v", err)
	}

	userID := uuid.New()
	email := fmt.Sprintf("wallet-route-%s@example.com", userID.String())
	if _, err := pool.Exec(ctx, `
		INSERT INTO users (id, first_name, last_name, email, password_hash, active, verified)
		VALUES ($1, 'Wallet', 'Route', $2, 'not-a-real-hash', TRUE, TRUE)
	`, pgtype.UUID{Bytes: userID, Valid: true}, email); err != nil {
		t.Fatalf("create route test user: %v", err)
	}

	cfg := &config.Config{JWTSecret: "0123456789abcdef0123456789abcdef"}
	utilService := utils.NewUtilService(cfg)
	token, err := utilService.GenerateAccessToken(userID.String(), time.Minute)
	if err != nil {
		t.Fatalf("generate access token: %v", err)
	}

	ledgerRepo := repo.NewLedgerRepository(pool)
	ledgerService := services.NewLedgerService(ledgerRepo)
	ledgerService.SetAuthRepository(repo.NewAuthRepository(pool))
	handler := NewWalletHandler(ledgerService)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	wallet := router.Group("/api/v1/wallet")
	wallet.Use(middleware.AuthMiddleware(utilService))
	wallet.GET("", handler.GetWallets)
	wallet.GET("/transactions", handler.ListTransactions)
	wallet.GET("/transactions/:id", handler.GetTransaction)
	wallet.GET("/transactions/:id/receipt", handler.GetTransactionReceipt)

	t.Run("requires authentication", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "/api/v1/wallet", nil)
		router.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", recorder.Code)
		}
	})

	t.Run("lazily creates and returns the single nationality-based wallet", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "/api/v1/wallet", nil)
		request.Header.Set("Authorization", "Bearer "+token)
		router.ServeHTTP(recorder, request)

		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
		}

		var response models.WalletListResponse
		if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
			t.Fatalf("decode wallet response: %v", err)
		}
		if len(response.Wallets) != 1 {
			t.Fatalf("wallets = %d, want 1", len(response.Wallets))
		}
		if response.Wallets[0].Currency != models.CurrencyNGN {
			t.Fatalf("wallets = %+v", response.Wallets)
		}
	})

	t.Run("lists empty wallet ledger and validates query", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "/api/v1/wallet/transactions?currency=ngn", nil)
		request.Header.Set("Authorization", "Bearer "+token)
		router.ServeHTTP(recorder, request)

		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
		}

		var response models.WalletTransactionsResponse
		if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
			t.Fatalf("decode wallet transactions response: %v", err)
		}
		if response.Limit != 20 || response.Offset != 0 {
			t.Fatalf("pagination = limit %d offset %d", response.Limit, response.Offset)
		}
		if len(response.Transactions) != 0 {
			t.Fatalf("transactions = %d, want 0", len(response.Transactions))
		}

		bad := httptest.NewRecorder()
		badRequest := httptest.NewRequest(http.MethodGet, "/api/v1/wallet/transactions?currency=US", nil)
		badRequest.Header.Set("Authorization", "Bearer "+token)
		router.ServeHTTP(bad, badRequest)
		if bad.Code != http.StatusBadRequest {
			t.Fatalf("bad currency status = %d, want 400", bad.Code)
		}

		badLimit := httptest.NewRecorder()
		badLimitRequest := httptest.NewRequest(http.MethodGet, "/api/v1/wallet/transactions?limit=0", nil)
		badLimitRequest.Header.Set("Authorization", "Bearer "+token)
		router.ServeHTTP(badLimit, badLimitRequest)
		if badLimit.Code != http.StatusBadRequest {
			t.Fatalf("bad limit status = %d, want 400", badLimit.Code)
		}
	})
	t.Run("returns transaction detail, JSON receipt and PDF receipt", func(t *testing.T) {
		_, availableAccountID, err := ledgerRepo.GetWalletAccountIDs(ctx, userID, models.CurrencyNGN)
		if err != nil {
			t.Fatalf("get wallet accounts: %v", err)
		}
		clearingAccount, err := ledgerService.EnsureAccount(
			ctx,
			repo.ProviderClearingAccountKey("wallet-route-test", models.CurrencyNGN),
			models.LedgerAccountTypeProviderClearing,
			models.CurrencyNGN,
			nil,
			nil,
		)
		if err != nil {
			t.Fatalf("ensure clearing account: %v", err)
		}
		posted, _, err := ledgerService.Post(ctx, services.PostingRequest{
			IdempotencyKey: "test:wallet-route:" + uuid.New().String(),
			Description:    "Test wallet credit",
			Currency:       models.CurrencyNGN,
			Metadata: map[string]any{
				"source":         "manual_credit",
				"payment_method": "card",
				"reference":      "test-ref",
			},
			Entries: []services.PostingEntry{
				{AccountID: clearingAccount.ID, Direction: models.LedgerDirectionDebit, AmountMinor: 12345},
				{AccountID: availableAccountID, Direction: models.LedgerDirectionCredit, AmountMinor: 12345},
			},
		})
		if err != nil {
			t.Fatalf("seed wallet transaction: %v", err)
		}

		detailRecorder := httptest.NewRecorder()
		detailRequest := httptest.NewRequest(
			http.MethodGet,
			"/api/v1/wallet/transactions/"+posted.ID.String(),
			nil,
		)
		detailRequest.Header.Set("Authorization", "Bearer "+token)
		router.ServeHTTP(detailRecorder, detailRequest)
		if detailRecorder.Code != http.StatusOK {
			t.Fatalf("detail status = %d, body = %s", detailRecorder.Code, detailRecorder.Body.String())
		}
		var detail models.WalletTransactionDetail
		if err := json.Unmarshal(detailRecorder.Body.Bytes(), &detail); err != nil {
			t.Fatalf("decode detail: %v", err)
		}
		if detail.TransactionID != posted.ID ||
			detail.Status != "completed" ||
			detail.WalletBucket != models.WalletBucketAvailable ||
			detail.Type != "manual_credit" ||
			detail.PaymentMethod != "card" ||
			detail.AmountMinor != 12345 ||
			len(detail.Entries) != 1 ||
			detail.Entries[0].WalletBucket != models.WalletBucketAvailable {
			t.Fatalf("detail = %+v", detail)
		}

		receiptRecorder := httptest.NewRecorder()
		receiptRequest := httptest.NewRequest(
			http.MethodGet,
			"/api/v1/wallet/transactions/"+posted.ID.String()+"/receipt",
			nil,
		)
		receiptRequest.Header.Set("Authorization", "Bearer "+token)
		router.ServeHTTP(receiptRecorder, receiptRequest)
		if receiptRecorder.Code != http.StatusOK {
			t.Fatalf("receipt JSON status = %d, body = %s", receiptRecorder.Code, receiptRecorder.Body.String())
		}
		var receipt models.WalletReceipt
		if err := json.Unmarshal(receiptRecorder.Body.Bytes(), &receipt); err != nil {
			t.Fatalf("decode receipt: %v", err)
		}
		if receipt.AmountDisplay != "NGN 123.45" ||
			receipt.User.Email != email ||
			receipt.TransactionID != posted.ID ||
			receipt.Type != "manual_credit" {
			t.Fatalf("receipt = %+v", receipt)
		}

		pdfRecorder := httptest.NewRecorder()
		pdfRequest := httptest.NewRequest(
			http.MethodGet,
			"/api/v1/wallet/transactions/"+posted.ID.String()+"/receipt?format=pdf",
			nil,
		)
		pdfRequest.Header.Set("Authorization", "Bearer "+token)
		router.ServeHTTP(pdfRecorder, pdfRequest)
		if pdfRecorder.Code != http.StatusOK {
			t.Fatalf("receipt PDF status = %d, body = %s", pdfRecorder.Code, pdfRecorder.Body.String())
		}
		if got := pdfRecorder.Header().Get("Content-Type"); got != "application/pdf" {
			t.Fatalf("receipt PDF content-type = %q", got)
		}
		if disposition := pdfRecorder.Header().Get("Content-Disposition"); !strings.Contains(disposition, "receipt-"+posted.ID.String()+".pdf") {
			t.Fatalf("receipt PDF disposition = %q", disposition)
		}
		if !strings.HasPrefix(pdfRecorder.Body.String(), "%PDF-1.4") ||
			!strings.Contains(pdfRecorder.Body.String(), "Top1 Wallet Receipt") {
			t.Fatalf("receipt PDF body is invalid")
		}

		acceptRecorder := httptest.NewRecorder()
		acceptRequest := httptest.NewRequest(
			http.MethodGet,
			"/api/v1/wallet/transactions/"+posted.ID.String()+"/receipt",
			nil,
		)
		acceptRequest.Header.Set("Authorization", "Bearer "+token)
		acceptRequest.Header.Set("Accept", "application/pdf")
		router.ServeHTTP(acceptRecorder, acceptRequest)
		if acceptRecorder.Code != http.StatusOK ||
			acceptRecorder.Header().Get("Content-Type") != "application/pdf" {
			t.Fatalf("Accept PDF response = %d %q", acceptRecorder.Code, acceptRecorder.Header().Get("Content-Type"))
		}

		badFormatRecorder := httptest.NewRecorder()
		badFormatRequest := httptest.NewRequest(
			http.MethodGet,
			"/api/v1/wallet/transactions/"+posted.ID.String()+"/receipt?format=html",
			nil,
		)
		badFormatRequest.Header.Set("Authorization", "Bearer "+token)
		router.ServeHTTP(badFormatRecorder, badFormatRequest)
		if badFormatRecorder.Code != http.StatusBadRequest {
			t.Fatalf("bad receipt format status = %d, want 400", badFormatRecorder.Code)
		}

		badIDRecorder := httptest.NewRecorder()
		badIDRequest := httptest.NewRequest(http.MethodGet, "/api/v1/wallet/transactions/not-a-uuid", nil)
		badIDRequest.Header.Set("Authorization", "Bearer "+token)
		router.ServeHTTP(badIDRecorder, badIDRequest)
		if badIDRecorder.Code != http.StatusBadRequest {
			t.Fatalf("bad transaction id status = %d, want 400", badIDRecorder.Code)
		}

		missingRecorder := httptest.NewRecorder()
		missingRequest := httptest.NewRequest(
			http.MethodGet,
			"/api/v1/wallet/transactions/"+uuid.New().String(),
			nil,
		)
		missingRequest.Header.Set("Authorization", "Bearer "+token)
		router.ServeHTTP(missingRecorder, missingRequest)
		if missingRecorder.Code != http.StatusNotFound {
			t.Fatalf("missing transaction status = %d, want 404", missingRecorder.Code)
		}
	})

}
