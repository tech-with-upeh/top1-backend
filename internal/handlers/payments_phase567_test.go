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

type fakeCampaignService struct {
	campaign *models.Campaign
	award    *models.CampaignAward
	created  bool
	err      error

	calls      int
	userID     string
	campaignID string
	creatorID  string
	amount     int64
	key        string
}

func (f *fakeCampaignService) CreateCampaign(
	ctx context.Context,
	ownerUserID string,
	title string,
	description string,
	currency string,
	budgetMinor int64,
) (*models.Campaign, error) {
	f.calls++
	f.userID = ownerUserID
	f.amount = budgetMinor
	return f.campaign, f.err
}
func (f *fakeCampaignService) GetCampaign(ctx context.Context, ownerUserID string, campaignID string) (*models.Campaign, error) {
	f.calls++
	f.userID = ownerUserID
	f.campaignID = campaignID
	return f.campaign, f.err
}
func (f *fakeCampaignService) ListCampaigns(ctx context.Context, ownerUserID string, limit int, offset int) (*models.CampaignListResponse, error) {
	f.calls++
	f.userID = ownerUserID
	return &models.CampaignListResponse{Campaigns: []models.Campaign{}, Limit: limit, Offset: offset}, f.err
}
func (f *fakeCampaignService) FundCampaign(ctx context.Context, ownerUserID string, campaignID string) (*models.Campaign, error) {
	f.calls++
	f.userID = ownerUserID
	f.campaignID = campaignID
	return f.campaign, f.err
}
func (f *fakeCampaignService) CloseCampaign(ctx context.Context, ownerUserID string, campaignID string) (*models.Campaign, error) {
	f.calls++
	f.userID = ownerUserID
	f.campaignID = campaignID
	return f.campaign, f.err
}
func (f *fakeCampaignService) AwardCampaign(ctx context.Context, adminUserID string, campaignID string, creatorUserID string, amountMinor int64, idempotencyKey string) (*models.CampaignAward, bool, error) {
	f.calls++
	f.userID = adminUserID
	f.campaignID = campaignID
	f.creatorID = creatorUserID
	f.amount = amountMinor
	f.key = idempotencyKey
	return f.award, f.created, f.err
}
func (f *fakeCampaignService) ListCampaignAwards(ctx context.Context, ownerUserID string, campaignID string, limit int, offset int) (*models.CampaignAwardListResponse, error) {
	f.calls++
	f.userID = ownerUserID
	f.campaignID = campaignID
	return &models.CampaignAwardListResponse{Awards: []models.CampaignAward{}, Limit: limit, Offset: offset}, f.err
}

type fakePayoutHandlerService struct {
	payout  *models.Payout
	created bool
	err     error
	calls   int
	userID  string
	key     string
}

func (f *fakePayoutHandlerService) CreatePayoutWithMeta(
	ctx context.Context,
	userID string,
	amountMinor int64,
	currency string,
	corridor string,
	bankCode string,
	accountNumber string,
	accountName string,
	meta map[string]string,
	idempotencyKey string,
) (*models.Payout, bool, error) {
	f.calls++
	f.userID = userID
	f.key = idempotencyKey
	return f.payout, f.created, f.err
}
func (f *fakePayoutHandlerService) GetPayout(ctx context.Context, userID string, payoutID string) (*models.Payout, error) {
	f.calls++
	f.userID = userID
	return f.payout, f.err
}
func (f *fakePayoutHandlerService) ListPayouts(ctx context.Context, userID string, limit int, offset int) (*models.PayoutListResponse, error) {
	f.calls++
	return &models.PayoutListResponse{Payouts: []models.Payout{}, Limit: limit, Offset: offset}, f.err
}
func (f *fakePayoutHandlerService) RefreshPayout(ctx context.Context, userID string, payoutID string) (*models.Payout, error) {
	f.calls++
	f.userID = userID
	return f.payout, f.err
}
func (f *fakePayoutHandlerService) AdminListPayouts(ctx context.Context, status string, limit int, offset int) (*models.PayoutListResponse, error) {
	f.calls++
	return &models.PayoutListResponse{Payouts: []models.Payout{}, Limit: limit, Offset: offset}, f.err
}
func (f *fakePayoutHandlerService) AdminRefreshPayout(ctx context.Context, payoutID string) (*models.Payout, error) {
	f.calls++
	return f.payout, f.err
}
func (f *fakePayoutHandlerService) QuotePayout(
	ctx context.Context,
	userID string,
	currency string,
	destinationCurrency string,
	destinationType string,
	destinationAmountMinor int64,
) (*models.PayoutQuote, error) {
	f.calls++
	f.userID = userID
	return &models.PayoutQuote{
		SourceCurrency:         "NGN",
		SourceAmountMinor:      destinationAmountMinor,
		DestinationCurrency:    destinationCurrency,
		DestinationType:        destinationType,
		DestinationAmountMinor: destinationAmountMinor,
		RecipientAmountMinor:   destinationAmountMinor,
	}, f.err
}
func (f *fakePayoutHandlerService) CreatePayoutAdvanced(
	ctx context.Context,
	request services.PayoutRequest,
) (*models.Payout, bool, error) {
	f.calls++
	f.userID = request.UserID
	f.key = request.IdempotencyKey
	return f.payout, f.created, f.err
}

type fakeFinanceService struct {
	err error
}

func (f *fakeFinanceService) ListPaymentIntents(ctx context.Context, status string, limit int, offset int) (*models.PaymentIntentListResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &models.PaymentIntentListResponse{PaymentIntents: []models.PaymentIntent{}, Limit: limit, Offset: offset}, nil
}
func (f *fakeFinanceService) ListWebhookEvents(ctx context.Context, status string, limit int, offset int) (*models.WebhookEventListResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &models.WebhookEventListResponse{Webhooks: []models.FlutterwaveWebhookEvent{}, Limit: limit, Offset: offset}, nil
}
func (f *fakeFinanceService) Summary(ctx context.Context) (*models.FinanceSummary, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &models.FinanceSummary{
		PaymentIntentsByStatus: map[string]int64{"pending": 1},
		WebhookEventsByStatus:  map[string]int64{"processed": 2},
		PayoutsByStatus:        map[string]int64{},
		LedgerBalances:         []models.LedgerAccountBalanceSummary{},
	}, nil
}
func (f *fakeFinanceService) AdminListPayouts(ctx context.Context, status string, limit int, offset int) (*models.PayoutListResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &models.PayoutListResponse{Payouts: []models.Payout{}, Limit: limit, Offset: offset}, nil
}
func (f *fakeFinanceService) AdminRefreshPayout(ctx context.Context, payoutID string) (*models.Payout, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &models.Payout{ID: uuid.New(), Status: models.PayoutStatusPaid}, nil
}

func phaseTestRouter(
	t *testing.T,
	campaignService CampaignService,
	payoutService PayoutService,
	financeService FinanceService,
) (*gin.Engine, string) {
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
	if campaignService != nil {
		h := NewCampaignHandler(campaignService)
		auth.POST("/campaigns", h.Create)
		auth.POST("/campaigns/:id/fund", h.Fund)
		auth.POST("/campaigns/:id/close", h.Close)
		auth.POST("/admin/campaigns/:id/awards", h.Award)
	}
	if payoutService != nil {
		h := NewPayoutHandler(payoutService)
		auth.POST("/wallet/payouts", h.Create)
		auth.POST("/wallet/payouts/quote", h.Quote)
		auth.GET("/wallet/payouts", h.List)
		auth.GET("/wallet/payouts/:id", h.Get)
		auth.POST("/wallet/payouts/:id/refresh", h.Refresh)
		withdrawals := auth.Group("/wallet/withdrawals")
		withdrawals.POST("", h.Create)
		withdrawals.POST("/quote", h.Quote)
		withdrawals.GET("", h.List)
		withdrawals.GET("/:id", h.Get)
		withdrawals.POST("/:id/refresh", h.Refresh)
	}
	if financeService != nil {
		h := NewFinanceHandler(financeService)
		auth.GET("/admin/payments/intents", h.ListPaymentIntents)
		auth.GET("/admin/payments/webhooks", h.ListWebhookEvents)
		auth.GET("/admin/payments/summary", h.Summary)
	}
	return router, token
}

func phaseRequest(router *gin.Engine, method, path, token, body, key string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	router.ServeHTTP(recorder, req)
	return recorder
}

func TestCampaignHandlerRoutesAndErrors(t *testing.T) {
	now := time.Now().UTC()
	campaign := &models.Campaign{ID: uuid.New(), OwnerUserID: uuid.New(), Title: "Launch", Currency: models.CurrencyNGN, BudgetMinor: 5000, Status: models.CampaignStatusDraft, CreatedAt: now, UpdatedAt: now}
	award := &models.CampaignAward{ID: uuid.New(), CampaignID: campaign.ID, CreatorUserID: uuid.New(), Currency: models.CurrencyNGN, AmountMinor: 1000, Status: models.CampaignAwardStatusReleased}

	service := &fakeCampaignService{campaign: campaign}
	router, token := phaseTestRouter(t, service, nil, nil)
	if recorder := phaseRequest(router, http.MethodPost, "/api/v1/campaigns", "", `{"title":"x"}`, ""); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("unauth create status = %d", recorder.Code)
	}
	if recorder := phaseRequest(router, http.MethodPost, "/api/v1/campaigns", token, `{"title":"Launch","currency":"NGN","budget_minor":5000}`, ""); recorder.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if recorder := phaseRequest(router, http.MethodPost, "/api/v1/campaigns/"+campaign.ID.String()+"/fund", token, "", ""); recorder.Code != http.StatusOK {
		t.Fatalf("fund status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if recorder := phaseRequest(router, http.MethodPost, "/api/v1/campaigns/"+campaign.ID.String()+"/close", token, "", ""); recorder.Code != http.StatusOK {
		t.Fatalf("close status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	service.award, service.created, service.err = award, true, nil
	recorder := phaseRequest(router, http.MethodPost, "/api/v1/admin/campaigns/"+campaign.ID.String()+"/awards", token, `{"creator_user_id":"`+award.CreatorUserID.String()+`","amount_minor":1000}`, "award-key")
	if recorder.Code != http.StatusCreated {
		t.Fatalf("award status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if service.key != "award-key" {
		t.Fatalf("award key = %q", service.key)
	}
	service.err = services.ErrCampaignInsufficientFunds
	if recorder := phaseRequest(router, http.MethodPost, "/api/v1/campaigns/"+campaign.ID.String()+"/fund", token, "", ""); recorder.Code != http.StatusBadRequest {
		t.Fatalf("insufficient fund status = %d", recorder.Code)
	}
	service.err = services.ErrCampaignAwardConflict
	if recorder := phaseRequest(router, http.MethodPost, "/api/v1/admin/campaigns/"+campaign.ID.String()+"/awards", token, `{"creator_user_id":"`+award.CreatorUserID.String()+`","amount_minor":1000}`, "award-key"); recorder.Code != http.StatusConflict {
		t.Fatalf("award conflict status = %d", recorder.Code)
	}
	service.err = services.ErrCampaignNotFound
	service.campaign = nil
	if recorder := phaseRequest(router, http.MethodPost, "/api/v1/campaigns/"+campaign.ID.String()+"/fund", token, "", ""); recorder.Code != http.StatusNotFound {
		t.Fatalf("not found fund status = %d", recorder.Code)
	}
}

func TestPayoutHandlerRoutesAndErrors(t *testing.T) {
	payout := &models.Payout{
		ID:                  uuid.New(),
		UserID:              uuid.New(),
		ProviderReference:   "top1-payout-test",
		Currency:            models.CurrencyNGN,
		AmountMinor:         5000,
		AccountNumberMasked: "****6789",
		Status:              models.PayoutStatusPaid,
	}
	service := &fakePayoutHandlerService{payout: payout, created: true}
	router, token := phaseTestRouter(t, nil, service, nil)
	if recorder := phaseRequest(router, http.MethodPost, "/api/v1/wallet/payouts", "", `{"amount_minor":5000}`, ""); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("unauth payout status = %d", recorder.Code)
	}
	body := `{"amount_minor":5000,"currency":"NGN","corridor":"NGN_BANK","account_bank":"044","account_number":"0123456789","account_name":"Ada"}`
	if recorder := phaseRequest(router, http.MethodPost, "/api/v1/wallet/payouts", token, body, "payout-key"); recorder.Code != http.StatusCreated {
		t.Fatalf("create payout status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if service.key != "payout-key" {
		t.Fatalf("payout key = %q", service.key)
	}
	for _, path := range []string{"/api/v1/wallet/payouts/quote", "/api/v1/wallet/withdrawals/quote"} {
		if recorder := phaseRequest(router, http.MethodPost, path, token, `{"destination_currency":"USDT","destination_amount_minor":5000000}`, ""); recorder.Code != http.StatusOK {
			t.Fatalf("POST %s status = %d, body = %s", path, recorder.Code, recorder.Body.String())
		}
	}
	if recorder := phaseRequest(router, http.MethodGet, "/api/v1/wallet/payouts", token, "", ""); recorder.Code != http.StatusOK {
		t.Fatalf("list payout status = %d", recorder.Code)
	}
	if recorder := phaseRequest(router, http.MethodGet, "/api/v1/wallet/payouts/"+payout.ID.String(), token, "", ""); recorder.Code != http.StatusOK {
		t.Fatalf("get payout status = %d", recorder.Code)
	}
	if recorder := phaseRequest(router, http.MethodPost, "/api/v1/wallet/payouts/"+payout.ID.String()+"/refresh", token, "", ""); recorder.Code != http.StatusOK {
		t.Fatalf("refresh payout status = %d", recorder.Code)
	}
	for _, tc := range []struct {
		err  error
		want int
	}{
		{services.ErrPayoutsDisabled, http.StatusServiceUnavailable},
		{services.ErrPayoutCorridorNotAllowed, http.StatusBadRequest},
		{services.ErrPayoutInsufficientFunds, http.StatusBadRequest},
		{services.ErrPayoutIdempotencyConflict, http.StatusConflict},
		{services.ErrPayoutProviderFailed, http.StatusBadGateway},
		{services.ErrPayoutInvalidAccountNumber, http.StatusBadRequest},
	} {
		service.err = tc.err
		recorder := phaseRequest(router, http.MethodPost, "/api/v1/wallet/payouts", token, body, "")
		if recorder.Code != tc.want {
			t.Fatalf("error %v status = %d, want %d", tc.err, recorder.Code, tc.want)
		}
		if strings.Contains(recorder.Body.String(), "0123456789") {
			t.Fatalf("payout error leaked account number: %s", recorder.Body.String())
		}
	}
	service.err = &services.PayoutCorridorError{
		Required: "GHS_BANK",
		Reason:   "corridor is not enabled for this deployment",
		Allowed:  []string{"GHS_BANK", "GHS_STABLECOIN"},
	}
	recorder := phaseRequest(router, http.MethodPost, "/api/v1/wallet/payouts", token, body, "")
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("detailed corridor error status = %d", recorder.Code)
	}
	bodyText := recorder.Body.String()
	for _, want := range []string{"GHS_BANK", "required_corridor", "allowed_corridors", "GHS_STABLECOIN"} {
		if !strings.Contains(bodyText, want) {
			t.Fatalf("detailed corridor error body = %s, missing %q", bodyText, want)
		}
	}
}

func TestFinanceHandlerRoutesAndErrors(t *testing.T) {
	service := &fakeFinanceService{}
	router, token := phaseTestRouter(t, nil, nil, service)
	for _, path := range []string{
		"/api/v1/admin/payments/intents",
		"/api/v1/admin/payments/webhooks",
		"/api/v1/admin/payments/summary",
	} {
		recorder := phaseRequest(router, http.MethodGet, path, token, "", "")
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s status = %d, body = %s", path, recorder.Code, recorder.Body.String())
		}
	}
	if recorder := phaseRequest(router, http.MethodGet, "/api/v1/admin/payments/summary", "", "", ""); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("unauth summary status = %d", recorder.Code)
	}
	service.err = services.ErrFinanceInvalidStatus
	if recorder := phaseRequest(router, http.MethodGet, "/api/v1/admin/payments/intents?status=bad", token, "", ""); recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid filter status = %d, want 400", recorder.Code)
	}
	service.err = errors.New("database unavailable")
	if recorder := phaseRequest(router, http.MethodGet, "/api/v1/admin/payments/summary", token, "", ""); recorder.Code != http.StatusInternalServerError {
		t.Fatalf("unexpected error status = %d, want 500", recorder.Code)
	}
}
