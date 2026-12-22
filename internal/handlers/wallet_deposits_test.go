package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"uuid"

	"top1/internal/config"
	"top1/internal/middleware"
	"top1/internal/models"
	"top1/internal/services"
	"top1/internal/utils"

	"github.com/gin-gonic/gin"
)

type fakeWalletDepositReader struct {
	err    error
	calls  int
	userID string
	limit  int
	offset int
}

func (f *fakeWalletDepositReader) ListDeposits(
	ctx context.Context,
	userID string,
	limit int,
	offset int,
) (*models.WalletDepositListResponse, error) {
	f.calls++
	f.userID = userID
	f.limit = limit
	f.offset = offset
	if f.err != nil {
		return nil, f.err
	}
	now := time.Now().UTC()
	return &models.WalletDepositListResponse{
		Deposits: []models.WalletDepositEntry{
			{
				ID:          uuid.New(),
				Type:        models.WalletDepositTypeFiatTopup,
				Status:      models.PaymentIntentStatusSucceeded,
				Currency:    models.CurrencyNGN,
				AmountMinor: 5000,
				Method:      "checkout",
				Provider:    models.PaymentProviderFlutterwave,
				CreatedAt:   now,
				UpdatedAt:   now,
			},
		},
		Limit:  limit,
		Offset: offset,
	}, nil
}

func TestWalletDepositHandlerList(t *testing.T) {
	cfg := &config.Config{JWTSecret: "0123456789abcdef0123456789abcdef"}
	utilService := utils.NewUtilService(cfg)
	userID := uuid.New()
	token, err := utilService.GenerateAccessToken(userID.String(), time.Minute)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}
	service := &fakeWalletDepositReader{}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	wallet := router.Group("/api/v1/wallet")
	wallet.Use(middleware.AuthMiddleware(utilService))
	wallet.GET("/deposits", NewWalletDepositHandler(service).List)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/wallet/deposits", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/wallet/deposits?limit=10&offset=5", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "fiat_topup") {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if service.calls != 1 || service.userID != userID.String() || service.limit != 10 || service.offset != 5 {
		t.Fatalf("service call = %+v", service)
	}

	service.err = services.ErrWalletDepositInvalidUserID
	req = httptest.NewRequest(http.MethodGet, "/api/v1/wallet/deposits", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("invalid user status = %d", rec.Code)
	}

	service.err = errors.New("boom")
	req = httptest.NewRequest(http.MethodGet, "/api/v1/wallet/deposits", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("error status = %d", rec.Code)
	}
}
