package handlers

import (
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

type fakePaymentIntentService struct {
	intent  *models.PaymentIntent
	created bool
	err     error

	createCalls    int
	userID         string
	amountMinor    int64
	currency       string
	idempotencyKey string

	initializeCalls int
	intentID        string

	getCalls int

	listCalls int
}

func (f *fakePaymentIntentService) CreatePaymentIntent(
	ctx context.Context,
	userID string,
	amountMinor int64,
	currency string,
	idempotencyKey string,
) (*models.PaymentIntent, bool, error) {
	f.createCalls++
	f.userID = userID
	f.amountMinor = amountMinor
	f.currency = currency
	f.idempotencyKey = idempotencyKey
	return f.intent, f.created, f.err
}

func (f *fakePaymentIntentService) InitializePaymentCheckout(
	ctx context.Context,
	userID string,
	intentID string,
) (*models.PaymentIntent, error) {
	f.initializeCalls++
	f.userID = userID
	f.intentID = intentID
	return f.intent, f.err
}

func (f *fakePaymentIntentService) GetPaymentIntent(
	ctx context.Context,
	userID string,
	intentID string,
) (*models.PaymentIntent, error) {
	f.getCalls++
	f.userID = userID
	f.intentID = intentID
	return f.intent, f.err
}

func (f *fakePaymentIntentService) ListPaymentIntents(
	ctx context.Context,
	userID string,
	limit int,
	offset int,
) (*models.PaymentIntentListResponse, error) {
	f.listCalls++
	f.userID = userID
	if f.err != nil {
		return nil, f.err
	}
	intents := []models.PaymentIntent{}
	if f.intent != nil {
		intents = append(intents, *f.intent)
	}
	return &models.PaymentIntentListResponse{
		PaymentIntents: intents,
		Limit:          limit,
		Offset:         offset,
	}, nil
}

func paymentIntentTestRouter(
	t *testing.T,
	service PaymentIntentService,
) (*gin.Engine, string, uuid.UUID) {
	t.Helper()

	cfg := &config.Config{JWTSecret: "0123456789abcdef0123456789abcdef"}
	utilService := utils.NewUtilService(cfg)
	userID := uuid.New()
	token, err := utilService.GenerateAccessToken(userID.String(), time.Minute)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}

	handler := NewPaymentIntentHandler(service)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	wallet := router.Group("/api/v1/wallet")
	wallet.Use(middleware.AuthMiddleware(utilService))
	wallet.POST("/payment-intents", handler.Create)
	wallet.GET("/payment-intents", handler.List)
	wallet.GET("/payment-intents/:id", handler.Get)
	wallet.POST("/payment-intents/:id/checkout", handler.InitializeCheckout)
	deposits := wallet.Group("/deposits")
	deposits.POST("/payment-intents", handler.Create)
	deposits.GET("/payment-intents", handler.List)
	deposits.GET("/payment-intents/:id", handler.Get)
	deposits.POST("/payment-intents/:id/checkout", handler.InitializeCheckout)
	return router, token, userID
}

func servePaymentIntentRequest(
	router *gin.Engine,
	method string,
	path string,
	token string,
	body string,
	idempotencyKey string,
) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	var request *http.Request
	if body == "" {
		request = httptest.NewRequest(method, path, nil)
	} else {
		request = httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	if idempotencyKey != "" {
		request.Header.Set("Idempotency-Key", idempotencyKey)
	}
	router.ServeHTTP(recorder, request)
	return recorder
}

func samplePaymentIntent(checkoutURL string) *models.PaymentIntent {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	intent := &models.PaymentIntent{
		ID:          uuid.New(),
		UserID:      uuid.New(),
		Provider:    models.PaymentProviderFlutterwave,
		TxRef:       "top1-topup-test",
		Currency:    models.CurrencyNGN,
		AmountMinor: 12500,
		Status:      models.PaymentIntentStatusPending,
		CreatedAt:   now,
		UpdatedAt:   now,
		ClientIdempotencyKey: func() *string {
			value := "internal-key"
			return &value
		}(),
		CheckoutInitializedAt: &now,
		CheckoutLastError: func() *string {
			value := "internal provider error"
			return &value
		}(),
	}
	if checkoutURL != "" {
		intent.CheckoutURL = &checkoutURL
	}
	return intent
}

func TestPaymentIntentHandlerAuthentication(t *testing.T) {
	service := &fakePaymentIntentService{intent: samplePaymentIntent("https://checkout.flutterwave.com/x"), created: true}
	router, _, _ := paymentIntentTestRouter(t, service)

	requests := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/v1/wallet/payment-intents", `{"amount_minor":10000,"currency":"NGN"}`},
		{http.MethodGet, "/api/v1/wallet/payment-intents/" + uuid.New().String(), ""},
		{http.MethodPost, "/api/v1/wallet/payment-intents/" + uuid.New().String() + "/checkout", ""},
	}
	for _, tc := range requests {
		recorder := servePaymentIntentRequest(router, tc.method, tc.path, "", tc.body, "")
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without auth status = %d, want 401", tc.method, tc.path, recorder.Code)
		}
	}
	if service.createCalls != 0 || service.getCalls != 0 || service.initializeCalls != 0 {
		t.Fatalf("service called without auth: create=%d get=%d init=%d",
			service.createCalls, service.getCalls, service.initializeCalls)
	}
}

func TestPaymentIntentHandlerCreate(t *testing.T) {
	t.Run("created returns 201 and passes header", func(t *testing.T) {
		account := samplePaymentIntent("")
		service := &fakePaymentIntentService{intent: account, created: true}
		router, token, userID := paymentIntentTestRouter(t, service)

		recorder := servePaymentIntentRequest(
			router,
			http.MethodPost,
			"/api/v1/wallet/payment-intents",
			token,
			`{"amount_minor":12500,"currency":"ngn"}`,
			"key-1",
		)
		if recorder.Code != http.StatusCreated {
			t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
		}
		if service.createCalls != 1 ||
			service.userID != userID.String() ||
			service.amountMinor != 12500 ||
			service.currency != "ngn" ||
			service.idempotencyKey != "key-1" {
			t.Fatalf("service args = calls %d user %q amount %d currency %q key %q",
				service.createCalls, service.userID, service.amountMinor, service.currency, service.idempotencyKey)
		}
		if strings.Contains(recorder.Body.String(), "internal-key") ||
			strings.Contains(recorder.Body.String(), "internal provider error") ||
			strings.Contains(recorder.Body.String(), "checkout_last_error") ||
			strings.Contains(recorder.Body.String(), "client_idempotency_key") {
			t.Fatalf("response leaked internal fields: %s", recorder.Body.String())
		}
	})

	t.Run("idempotent replay returns 200", func(t *testing.T) {
		service := &fakePaymentIntentService{intent: samplePaymentIntent(""), created: false}
		router, token, _ := paymentIntentTestRouter(t, service)
		recorder := servePaymentIntentRequest(
			router,
			http.MethodPost,
			"/api/v1/wallet/payment-intents",
			token,
			`{"amount_minor":12500}`,
			"",
		)
		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
		}
	})

	t.Run("malformed JSON returns 400 without service call", func(t *testing.T) {
		service := &fakePaymentIntentService{intent: samplePaymentIntent(""), created: true}
		router, token, _ := paymentIntentTestRouter(t, service)
		for _, body := range []string{`{"amount_minor":`, `[]`, ``, `{"amount_minor":"ten"}`} {
			recorder := servePaymentIntentRequest(
				router,
				http.MethodPost,
				"/api/v1/wallet/payment-intents",
				token,
				body,
				"",
			)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("body %q status = %d, want 400", body, recorder.Code)
			}
		}
		if service.createCalls != 0 {
			t.Fatalf("service calls = %d, want 0", service.createCalls)
		}
	})

	cases := []struct {
		name       string
		serviceErr error
		wantStatus int
		wantBody   string
	}{
		{
			name:       "invalid amount returns 400",
			serviceErr: services.ErrPaymentIntentInvalidAmount,
			wantStatus: http.StatusBadRequest,
			wantBody:   "amount_minor must be between",
		},
		{
			name:       "unsupported currency returns 400",
			serviceErr: services.ErrPaymentIntentUnsupportedCurrency,
			wantStatus: http.StatusBadRequest,
			wantBody:   "Top-up currency must match your wallet base currency",
		},
		{
			name:       "invalid idempotency key returns 400",
			serviceErr: services.ErrPaymentIntentInvalidIdempotency,
			wantStatus: http.StatusBadRequest,
			wantBody:   "Idempotency-Key is invalid",
		},
		{
			name:       "idempotency conflict returns 409",
			serviceErr: services.ErrPaymentIntentIdempotencyConflict,
			wantStatus: http.StatusConflict,
			wantBody:   "different payment parameters",
		},
		{
			name:       "invalid user returns 401",
			serviceErr: services.ErrPaymentIntentInvalidUserID,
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
			service := &fakePaymentIntentService{err: tc.serviceErr}
			router, token, _ := paymentIntentTestRouter(t, service)
			recorder := servePaymentIntentRequest(
				router,
				http.MethodPost,
				"/api/v1/wallet/payment-intents",
				token,
				`{"amount_minor":12500,"currency":"NGN"}`,
				"",
			)
			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d, body = %s",
					recorder.Code, tc.wantStatus, recorder.Body.String())
			}
			if tc.wantBody != "" && !strings.Contains(recorder.Body.String(), tc.wantBody) {
				t.Fatalf("body = %s, want substring %q", recorder.Body.String(), tc.wantBody)
			}
			if strings.Contains(recorder.Body.String(), "database unavailable") {
				t.Fatalf("error response leaked internal detail: %s", recorder.Body.String())
			}
		})
	}
}

func TestPaymentIntentHandlerGet(t *testing.T) {
	t.Run("returns stored intent", func(t *testing.T) {
		intent := samplePaymentIntent("https://checkout.flutterwave.com/x")
		service := &fakePaymentIntentService{intent: intent}
		router, token, userID := paymentIntentTestRouter(t, service)

		recorder := servePaymentIntentRequest(
			router,
			http.MethodGet,
			"/api/v1/wallet/payment-intents/"+intent.ID.String(),
			token,
			"",
			"",
		)
		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
		}
		if service.getCalls != 1 ||
			service.userID != userID.String() ||
			service.intentID != intent.ID.String() {
			t.Fatalf("service args = calls %d user %q intent %q",
				service.getCalls, service.userID, service.intentID)
		}
		var response models.PaymentIntent
		if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if response.ID != intent.ID || response.CheckoutURL == nil ||
			*response.CheckoutURL != "https://checkout.flutterwave.com/x" {
			t.Fatalf("response = %+v", response)
		}
		if strings.Contains(recorder.Body.String(), "internal provider error") ||
			strings.Contains(recorder.Body.String(), "checkout_last_error") ||
			strings.Contains(recorder.Body.String(), "client_idempotency_key") {
			t.Fatalf("response leaked internal fields: %s", recorder.Body.String())
		}
	})

	cases := []struct {
		name       string
		serviceErr error
		wantStatus int
	}{
		{name: "invalid ID returns 400", serviceErr: services.ErrPaymentIntentInvalidID, wantStatus: http.StatusBadRequest},
		{name: "not found returns 404", serviceErr: services.ErrPaymentIntentNotFound, wantStatus: http.StatusNotFound},
		{name: "invalid user returns 401", serviceErr: services.ErrPaymentIntentInvalidUserID, wantStatus: http.StatusUnauthorized},
		{name: "unexpected error returns 500", serviceErr: errors.New("database unavailable"), wantStatus: http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			service := &fakePaymentIntentService{err: tc.serviceErr}
			router, token, _ := paymentIntentTestRouter(t, service)
			recorder := servePaymentIntentRequest(
				router,
				http.MethodGet,
				"/api/v1/wallet/payment-intents/"+uuid.New().String(),
				token,
				"",
				"",
			)
			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d, body = %s",
					recorder.Code, tc.wantStatus, recorder.Body.String())
			}
		})
	}
}

func TestPaymentIntentHandlerInitializeCheckout(t *testing.T) {
	t.Run("returns intent with checkout url", func(t *testing.T) {
		intent := samplePaymentIntent("https://checkout.flutterwave.com/x")
		service := &fakePaymentIntentService{intent: intent}
		router, token, userID := paymentIntentTestRouter(t, service)

		recorder := servePaymentIntentRequest(
			router,
			http.MethodPost,
			"/api/v1/wallet/payment-intents/"+intent.ID.String()+"/checkout",
			token,
			"",
			"",
		)
		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
		}
		if service.initializeCalls != 1 ||
			service.userID != userID.String() ||
			service.intentID != intent.ID.String() {
			t.Fatalf("service args = calls %d user %q intent %q",
				service.initializeCalls, service.userID, service.intentID)
		}
		var response models.PaymentIntent
		if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if response.CheckoutURL == nil || *response.CheckoutURL != "https://checkout.flutterwave.com/x" {
			t.Fatalf("response = %+v", response)
		}
	})

	cases := []struct {
		name       string
		serviceErr error
		wantStatus int
	}{
		{name: "invalid ID returns 400", serviceErr: services.ErrPaymentIntentInvalidID, wantStatus: http.StatusBadRequest},
		{name: "not found returns 404", serviceErr: services.ErrPaymentIntentNotFound, wantStatus: http.StatusNotFound},
		{name: "not payable returns 409", serviceErr: services.ErrPaymentIntentNotPayable, wantStatus: http.StatusConflict},
		{name: "in progress returns 409", serviceErr: services.ErrPaymentIntentCheckoutInProgress, wantStatus: http.StatusConflict},
		{name: "not configured returns 503", serviceErr: services.ErrPaymentIntentCheckoutNotConfigured, wantStatus: http.StatusServiceUnavailable},
		{
			name:       "provider failure returns 502",
			serviceErr: fmt.Errorf("%w: raw provider detail", services.ErrPaymentIntentCheckoutProviderFailed),
			wantStatus: http.StatusBadGateway,
		},
		{name: "unexpected error returns 500", serviceErr: errors.New("database unavailable"), wantStatus: http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			service := &fakePaymentIntentService{err: tc.serviceErr}
			router, token, _ := paymentIntentTestRouter(t, service)
			recorder := servePaymentIntentRequest(
				router,
				http.MethodPost,
				"/api/v1/wallet/payment-intents/"+uuid.New().String()+"/checkout",
				token,
				"",
				"",
			)
			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d, body = %s",
					recorder.Code, tc.wantStatus, recorder.Body.String())
			}
			if strings.Contains(recorder.Body.String(), "raw provider detail") ||
				strings.Contains(recorder.Body.String(), "database unavailable") {
				t.Fatalf("response leaked internal detail: %s", recorder.Body.String())
			}
		})
	}
}

func TestPaymentIntentHandlerListDepositsRoute(t *testing.T) {
	intent := samplePaymentIntent("")
	service := &fakePaymentIntentService{intent: intent}
	router, token, userID := paymentIntentTestRouter(t, service)
	for _, path := range []string{
		"/api/v1/wallet/deposits/payment-intents?limit=10&offset=0",
		"/api/v1/wallet/payment-intents?limit=10&offset=0",
	} {
		service.listCalls = 0
		rec := servePaymentIntentRequest(router, http.MethodGet, path, token, "", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d body=%s", path, rec.Code, rec.Body.String())
		}
		if service.listCalls != 1 || service.userID != userID.String() {
			t.Fatalf("list calls = %d user = %q", service.listCalls, service.userID)
		}
		if !strings.Contains(rec.Body.String(), intent.TxRef) {
			t.Fatalf("GET %s body = %s", path, rec.Body.String())
		}
	}
	rec := servePaymentIntentRequest(router, http.MethodGet, "/api/v1/wallet/deposits/payment-intents?limit=bad", token, "", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad pagination status = %d", rec.Code)
	}
}
