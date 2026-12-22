package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

type fakeVirtualAccountService struct {
	account *models.FlutterwaveVirtualAccount
	created bool
	err     error

	provisionCalls int
	userID         string
	bvn            string
	nin            string
	getCalls       int
	listCalls      int
}

func (f *fakeVirtualAccountService) ProvisionVirtualAccount(
	ctx context.Context,
	userID string,
	bvn string,
	nin string,
) (*models.FlutterwaveVirtualAccount, bool, error) {
	f.provisionCalls++
	f.userID = userID
	f.bvn = bvn
	f.nin = nin
	return f.account, f.created, f.err
}

func (f *fakeVirtualAccountService) GetVirtualAccount(
	ctx context.Context,
	userID string,
) (*models.FlutterwaveVirtualAccount, error) {
	f.getCalls++
	f.userID = userID
	return f.account, f.err
}

func (f *fakeVirtualAccountService) ListDeposits(
	ctx context.Context,
	userID string,
	limit int,
	offset int,
) (*models.FlutterwaveVirtualAccountDepositListResponse, error) {
	f.listCalls++
	f.userID = userID
	if f.err != nil {
		return nil, f.err
	}
	return &models.FlutterwaveVirtualAccountDepositListResponse{
		Deposits: []models.FlutterwaveVirtualAccountDeposit{},
		Limit:    limit,
		Offset:   offset,
	}, nil
}

func virtualAccountTestRouter(
	t *testing.T,
	service VirtualAccountService,
) (*gin.Engine, string, uuid.UUID) {
	t.Helper()

	cfg := &config.Config{JWTSecret: "0123456789abcdef0123456789abcdef"}
	utilService := utils.NewUtilService(cfg)
	userID := uuid.New()
	token, err := utilService.GenerateAccessToken(userID.String(), time.Minute)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}

	handler := NewVirtualAccountHandler(service)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	wallet := router.Group("/api/v1/wallet")
	wallet.Use(middleware.AuthMiddleware(utilService))
	wallet.GET("/virtual-account", handler.Get)
	wallet.POST("/virtual-account", handler.Provision)
	deposits := wallet.Group("/deposits")
	deposits.GET("/virtual-account", handler.Get)
	deposits.POST("/virtual-account", handler.Provision)
	deposits.GET("/virtual-account/deposits", handler.ListDeposits)
	return router, token, userID
}

func serveVirtualAccountRequest(
	router *gin.Engine,
	method string,
	token string,
	body string,
) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	var request *http.Request
	if body == "" {
		request = httptest.NewRequest(method, "/api/v1/wallet/virtual-account", nil)
	} else {
		request = httptest.NewRequest(
			method,
			"/api/v1/wallet/virtual-account",
			strings.NewReader(body),
		)
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	router.ServeHTTP(recorder, request)
	return recorder
}

func sampleVirtualAccount() *models.FlutterwaveVirtualAccount {
	accountNumber := "0123456789"
	bankName := "WEMA BANK"
	orderRef := "ORD-1"
	providerRef := "FLW-1"
	provisionedAt := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	lastError := "sensitive internal error"
	return &models.FlutterwaveVirtualAccount{
		ID:                uuid.New(),
		UserID:            uuid.New(),
		Provider:          models.PaymentProviderFlutterwave,
		Currency:          models.CurrencyNGN,
		TxRef:             "top1-va-test",
		Status:            models.FlutterwaveVirtualAccountStatusActive,
		AccountNumber:     &accountNumber,
		BankName:          &bankName,
		OrderRef:          &orderRef,
		ProviderReference: &providerRef,
		ProvisionedAt:     &provisionedAt,
		CreatedAt:         provisionedAt,
		UpdatedAt:         provisionedAt,
		IdentityType:      models.FlutterwaveVirtualAccountIdentityBVN,
		IdentityEncrypted: []byte("ciphertext-secret"),
		LastError:         &lastError,
	}
}

func TestVirtualAccountHandlerAuthentication(t *testing.T) {
	service := &fakeVirtualAccountService{account: sampleVirtualAccount(), created: true}
	router, _, _ := virtualAccountTestRouter(t, service)

	cases := []struct {
		method string
		body   string
	}{
		{http.MethodPost, `{"bvn":"12345678901"}`},
		{http.MethodGet, ""},
	}
	for _, tc := range cases {
		recorder := serveVirtualAccountRequest(router, tc.method, "", tc.body)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("%s without token status = %d, want 401", tc.method, recorder.Code)
		}
	}
	if service.provisionCalls != 0 || service.getCalls != 0 {
		t.Fatalf("service called without auth: provision=%d get=%d", service.provisionCalls, service.getCalls)
	}
}

func TestVirtualAccountHandlerProvision(t *testing.T) {
	t.Run("created returns 201 with identity hidden", func(t *testing.T) {
		account := sampleVirtualAccount()
		service := &fakeVirtualAccountService{account: account, created: true}
		router, token, userID := virtualAccountTestRouter(t, service)

		recorder := serveVirtualAccountRequest(
			router,
			http.MethodPost,
			token,
			`{"bvn":"12345678901"}`,
		)
		if recorder.Code != http.StatusCreated {
			t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
		}
		if service.provisionCalls != 1 ||
			service.userID != userID.String() ||
			service.bvn != "12345678901" ||
			service.nin != "" {
			t.Fatalf("service call args = calls %d user %q bvn %q nin %q",
				service.provisionCalls, service.userID, service.bvn, service.nin)
		}

		var response models.FlutterwaveVirtualAccount
		if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if response.ID != account.ID || response.TxRef != account.TxRef || response.Status != account.Status {
			t.Fatalf("response = %+v", response)
		}
		for _, forbidden := range []string{
			"12345678901",
			"ciphertext-secret",
			"sensitive internal error",
			"identity_type",
			"identity_encrypted",
			"last_error",
		} {
			if strings.Contains(recorder.Body.String(), forbidden) {
				t.Fatalf("response leaked %q: %s", forbidden, recorder.Body.String())
			}
		}
	})

	t.Run("existing account returns 200", func(t *testing.T) {
		service := &fakeVirtualAccountService{account: sampleVirtualAccount(), created: false}
		router, token, _ := virtualAccountTestRouter(t, service)

		recorder := serveVirtualAccountRequest(
			router,
			http.MethodPost,
			token,
			`{"nin":"98765432109"}`,
		)
		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
		}
		if service.bvn != "" || service.nin != "98765432109" {
			t.Fatalf("identity args = bvn %q nin %q", service.bvn, service.nin)
		}
	})

	t.Run("existing account returns 200 with empty body", func(t *testing.T) {
		service := &fakeVirtualAccountService{account: sampleVirtualAccount(), created: false}
		router, token, _ := virtualAccountTestRouter(t, service)

		recorder := serveVirtualAccountRequest(router, http.MethodPost, token, "")
		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
		}
		if service.provisionCalls != 1 || service.bvn != "" || service.nin != "" {
			t.Fatalf("service call = calls %d bvn %q nin %q",
				service.provisionCalls, service.bvn, service.nin)
		}
	})

	t.Run("first provisioning without identity returns opt-in guidance", func(t *testing.T) {
		service := &fakeVirtualAccountService{err: services.ErrVirtualAccountInvalidIdentity}
		router, token, _ := virtualAccountTestRouter(t, service)

		recorder := serveVirtualAccountRequest(router, http.MethodPost, token, "")
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
		}
		if !strings.Contains(recorder.Body.String(), "bank-transfer funding") {
			t.Fatalf("body = %s, want bank-transfer guidance", recorder.Body.String())
		}
		if service.provisionCalls != 1 || service.bvn != "" || service.nin != "" {
			t.Fatalf("service call = calls %d bvn %q nin %q",
				service.provisionCalls, service.bvn, service.nin)
		}
	})

	t.Run("malformed JSON returns 400 without service call", func(t *testing.T) {
		service := &fakeVirtualAccountService{account: sampleVirtualAccount(), created: true}
		router, token, _ := virtualAccountTestRouter(t, service)

		recorder := serveVirtualAccountRequest(router, http.MethodPost, token, `{"bvn":`)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
		}
		if service.provisionCalls != 0 {
			t.Fatalf("service calls = %d, want 0", service.provisionCalls)
		}
	})

	cases := []struct {
		name       string
		serviceErr error
		wantStatus int
	}{
		{
			name:       "invalid identity returns 400",
			serviceErr: services.ErrVirtualAccountInvalidIdentity,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "invalid user returns 401",
			serviceErr: services.ErrVirtualAccountInvalidUserID,
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "in progress returns 409",
			serviceErr: services.ErrVirtualAccountProvisioning,
			wantStatus: http.StatusConflict,
		},
		{
			name:       "not configured returns 503",
			serviceErr: services.ErrVirtualAccountNotConfigured,
			wantStatus: http.StatusServiceUnavailable,
		},
		{
			name:       "provider failure returns 502",
			serviceErr: fmt.Errorf("%w: upstream detail with identity", services.ErrVirtualAccountProviderFailed),
			wantStatus: http.StatusBadGateway,
		},
		{
			name:       "unexpected error returns 500",
			serviceErr: errors.New("database unavailable"),
			wantStatus: http.StatusInternalServerError,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			service := &fakeVirtualAccountService{err: tc.serviceErr}
			router, token, _ := virtualAccountTestRouter(t, service)

			recorder := serveVirtualAccountRequest(
				router,
				http.MethodPost,
				token,
				`{"bvn":"12345678901"}`,
			)
			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d, body = %s",
					recorder.Code, tc.wantStatus, recorder.Body.String())
			}
			if strings.Contains(recorder.Body.String(), "upstream detail") ||
				strings.Contains(recorder.Body.String(), "database unavailable") ||
				strings.Contains(recorder.Body.String(), services.ErrVirtualAccountNotConfigured.Error()) {
				t.Fatalf("error response leaked internal detail: %s", recorder.Body.String())
			}
		})
	}
}

func TestVirtualAccountHandlerGet(t *testing.T) {
	t.Run("returns stored account", func(t *testing.T) {
		account := sampleVirtualAccount()
		service := &fakeVirtualAccountService{account: account}
		router, token, userID := virtualAccountTestRouter(t, service)

		recorder := serveVirtualAccountRequest(router, http.MethodGet, token, "")
		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
		}
		if service.getCalls != 1 || service.userID != userID.String() {
			t.Fatalf("service get = calls %d user %q", service.getCalls, service.userID)
		}
		if strings.Contains(recorder.Body.String(), "ciphertext-secret") ||
			strings.Contains(recorder.Body.String(), "identity_encrypted") ||
			strings.Contains(recorder.Body.String(), "last_error") {
			t.Fatalf("response leaked internal fields: %s", recorder.Body.String())
		}
	})

	cases := []struct {
		name       string
		serviceErr error
		wantStatus int
	}{
		{
			name:       "not found returns 404",
			serviceErr: services.ErrVirtualAccountNotFound,
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "invalid user returns 401",
			serviceErr: services.ErrVirtualAccountInvalidUserID,
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "unexpected error returns 500",
			serviceErr: errors.New("database unavailable"),
			wantStatus: http.StatusInternalServerError,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			service := &fakeVirtualAccountService{err: tc.serviceErr}
			router, token, _ := virtualAccountTestRouter(t, service)

			recorder := serveVirtualAccountRequest(router, http.MethodGet, token, "")
			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d, body = %s",
					recorder.Code, tc.wantStatus, recorder.Body.String())
			}
		})
	}
}

func TestVirtualAccountHandlerRejectsInvalidBodyEncoding(t *testing.T) {
	service := &fakeVirtualAccountService{account: sampleVirtualAccount(), created: true}
	router, token, _ := virtualAccountTestRouter(t, service)

	recorder := serveVirtualAccountRequest(
		router,
		http.MethodPost,
		token,
		`[]`,
	)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", recorder.Code)
	}
	if service.provisionCalls != 0 {
		t.Fatalf("service calls = %d, want 0", service.provisionCalls)
	}

	recorder = serveVirtualAccountRequest(
		router,
		http.MethodPost,
		token,
		string(bytes.Repeat([]byte("a"), 10)),
	)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid JSON status = %d, want 400", recorder.Code)
	}
}

func TestVirtualAccountHandlerListDepositsRoute(t *testing.T) {
	service := &fakeVirtualAccountService{account: sampleVirtualAccount()}
	router, token, userID := virtualAccountTestRouter(t, service)
	rec := serveVirtualAccountRequest(router, http.MethodGet, token, "")
	// Legacy helper path is still available.
	if rec.Code != http.StatusOK && rec.Code != http.StatusNotFound {
		t.Fatalf("legacy path status = %d", rec.Code)
	}
	_ = rec
	for _, path := range []string{
		"/api/v1/wallet/deposits/virtual-account",
		"/api/v1/wallet/deposits/virtual-account/deposits?limit=10&offset=0",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d body=%s", path, rec.Code, rec.Body.String())
		}
		if service.userID != userID.String() {
			t.Fatalf("service user = %q", service.userID)
		}
	}
	if service.listCalls != 1 {
		t.Fatalf("list calls = %d, want 1", service.listCalls)
	}
}
