package handlers

import (
	"context"
	"errors"
	"io"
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

type fakeStablecoinHandlerService struct {
	err        error
	deposit    *models.CryptoDeposit
	conversion *models.WalletConversion
	created    bool
	calls      int
	coin       string
	network    string
	txHash     string
	amount     int64
}

func (f *fakeStablecoinHandlerService) GetDepositConfig(ctx context.Context, userID string) (*models.StablecoinDepositConfig, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return &models.StablecoinDepositConfig{
		Enabled: true,
		DepositAddresses: []models.StablecoinDepositAddress{
			{Coin: "USDT", Network: "POLYGON", Address: "0xUSDT"},
		},
		ConvertibleFiat: []string{"NGN", "USD"},
	}, nil
}
func (f *fakeStablecoinHandlerService) CreateCryptoDeposit(
	ctx context.Context, userID string, coin string, network string, txHash string, amountMinor int64,
) (*models.CryptoDeposit, bool, error) {
	f.calls++
	f.coin, f.network, f.txHash, f.amount = coin, network, txHash, amountMinor
	return f.deposit, f.created, f.err
}
func (f *fakeStablecoinHandlerService) ListCryptoDeposits(ctx context.Context, userID string, limit int, offset int) (*models.CryptoDepositListResponse, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return &models.CryptoDepositListResponse{Deposits: []models.CryptoDeposit{}, Limit: limit, Offset: offset}, nil
}
func (f *fakeStablecoinHandlerService) GetCryptoDeposit(ctx context.Context, userID string, depositID string) (*models.CryptoDeposit, error) {
	f.calls++
	return f.deposit, f.err
}
func (f *fakeStablecoinHandlerService) ListConversions(ctx context.Context, userID string, limit int, offset int) (*models.WalletConversionListResponse, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return &models.WalletConversionListResponse{Conversions: []models.WalletConversion{}, Limit: limit, Offset: offset}, nil
}
func (f *fakeStablecoinHandlerService) GetConversion(ctx context.Context, userID string, conversionID string) (*models.WalletConversion, error) {
	f.calls++
	return f.conversion, f.err
}
func (f *fakeStablecoinHandlerService) RefreshConversion(ctx context.Context, userID string, conversionID string) (*models.WalletConversion, error) {
	f.calls++
	return f.conversion, f.err
}

func stablecoinTestRouter(t *testing.T, service StablecoinService) (*gin.Engine, string) {
	t.Helper()
	cfg := &config.Config{JWTSecret: "0123456789abcdef0123456789abcdef"}
	utilService := utils.NewUtilService(cfg)
	token, err := utilService.GenerateAccessToken(uuid.New().String(), time.Minute)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	auth := router.Group("/api/v1")
	auth.Use(middleware.AuthMiddleware(utilService))
	h := NewStablecoinHandler(service)
	auth.GET("/wallet/crypto-deposit-addresses", h.GetDepositAddresses)
	auth.POST("/wallet/crypto-deposits", h.CreateCryptoDeposit)
	auth.GET("/wallet/crypto-deposits", h.ListCryptoDeposits)
	auth.GET("/wallet/crypto-deposits/:id", h.GetCryptoDeposit)
	auth.GET("/wallet/conversions", h.ListConversions)
	auth.GET("/wallet/conversions/:id", h.GetConversion)
	auth.POST("/wallet/conversions/:id/refresh", h.RefreshConversion)
	deposits := auth.Group("/wallet/deposits")
	deposits.GET("/crypto-addresses", h.GetDepositAddresses)
	deposits.POST("/crypto", h.CreateCryptoDeposit)
	deposits.GET("/crypto", h.ListCryptoDeposits)
	deposits.GET("/crypto/:id", h.GetCryptoDeposit)
	deposits.GET("/conversions", h.ListConversions)
	deposits.GET("/conversions/:id", h.GetConversion)
	deposits.POST("/conversions/:id/refresh", h.RefreshConversion)
	return router, token
}

func stablecoinRequest(router *gin.Engine, method, path, token, body string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestStablecoinHandlerRoutesAndErrors(t *testing.T) {
	deposit := &models.CryptoDeposit{
		ID: uuid.New(), Coin: "USDT", Network: "POLYGON",
		TxHash: "0xabc12345", AmountMinor: 5_000_000,
		Status: models.CryptoDepositStatusPending,
	}
	conversion := &models.WalletConversion{
		ID: uuid.New(), SourceCurrency: "USDT", DestinationCurrency: "NGN",
		SourceAmountMinor: 5_000_000, DestinationAmountMinor: 7_000_000,
		Status: models.WalletConversionStatusProcessing,
	}
	service := &fakeStablecoinHandlerService{
		deposit: deposit, conversion: conversion, created: true,
	}
	router, token := stablecoinTestRouter(t, service)

	if rec := stablecoinRequest(router, http.MethodGet, "/api/v1/wallet/crypto-deposit-addresses", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth deposit addresses status = %d", rec.Code)
	}
	for _, path := range []string{
		"/api/v1/wallet/crypto-deposit-addresses",
		"/api/v1/wallet/deposits/crypto-addresses",
	} {
		if rec := stablecoinRequest(router, http.MethodGet, path, token, ""); rec.Code != http.StatusOK ||
			!strings.Contains(rec.Body.String(), "POLYGON") {
			t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body.String())
		}
	}
	if rec := stablecoinRequest(router, http.MethodPost, "/api/v1/wallet/crypto-deposits", token,
		`{"coin":"USDT","network":"POLYGON","tx_hash":"0xabc12345","amount_minor":5000000}`); rec.Code != http.StatusCreated {
		t.Fatalf("create deposit = %d %s", rec.Code, rec.Body.String())
	}
	if service.coin != "USDT" || service.network != "POLYGON" || service.txHash != "0xabc12345" || service.amount != 5_000_000 {
		t.Fatalf("create deposit args = %+v", service)
	}
	if rec := stablecoinRequest(router, http.MethodPost, "/api/v1/wallet/crypto-deposits", token,
		`{}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid create deposit = %d", rec.Code)
	}
	if rec := stablecoinRequest(router, http.MethodGet, "/api/v1/wallet/crypto-deposits", token, ""); rec.Code != http.StatusOK {
		t.Fatalf("list deposits = %d", rec.Code)
	}
	if rec := stablecoinRequest(router, http.MethodGet, "/api/v1/wallet/crypto-deposits/"+deposit.ID.String(), token, ""); rec.Code != http.StatusOK {
		t.Fatalf("get deposit = %d", rec.Code)
	}
	if rec := stablecoinRequest(router, http.MethodGet, "/api/v1/wallet/conversions", token, ""); rec.Code != http.StatusOK {
		t.Fatalf("list conversions = %d", rec.Code)
	}
	if rec := stablecoinRequest(router, http.MethodGet, "/api/v1/wallet/conversions/"+conversion.ID.String(), token, ""); rec.Code != http.StatusOK {
		t.Fatalf("get conversion = %d", rec.Code)
	}
	if rec := stablecoinRequest(router, http.MethodPost, "/api/v1/wallet/conversions/"+conversion.ID.String()+"/refresh", token, ""); rec.Code != http.StatusOK {
		t.Fatalf("refresh conversion = %d", rec.Code)
	}

	for _, tc := range []struct {
		err  error
		want int
	}{
		{services.ErrStablecoinInvalidCoin, http.StatusBadRequest},
		{services.ErrStablecoinInvalidNetwork, http.StatusBadRequest},
		{services.ErrStablecoinDepositNotVerified, http.StatusBadRequest},
		{services.ErrStablecoinDepositAmountMismatch, http.StatusBadRequest},
		{services.ErrStablecoinDepositDuplicate, http.StatusConflict},
		{services.ErrStablecoinConversionNotFound, http.StatusNotFound},
		{services.ErrStablecoinDepositNotFound, http.StatusNotFound},
		{services.ErrStablecoinStateConflict, http.StatusConflict},
		{services.ErrStablecoinFundingDisabled, http.StatusServiceUnavailable},
		{services.ErrStablecoinServiceNotConfigured, http.StatusServiceUnavailable},
		{services.ErrStablecoinProviderFailed, http.StatusBadGateway},
		{services.ErrStablecoinInvalidProviderReply, http.StatusBadGateway},
		{errors.New("unexpected"), http.StatusInternalServerError},
	} {
		service.err = tc.err
		rec := stablecoinRequest(router, http.MethodPost, "/api/v1/wallet/crypto-deposits", token,
			`{"coin":"USDT","network":"POLYGON","tx_hash":"0xabc12345"}`)
		if rec.Code != tc.want {
			t.Fatalf("error %v status = %d, want %d, body = %s", tc.err, rec.Code, tc.want, rec.Body.String())
		}
	}
}
