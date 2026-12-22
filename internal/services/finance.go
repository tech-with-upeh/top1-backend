package services

import (
	"context"
	"errors"
	"strings"
	"time"

	"top1/internal/models"
	"top1/internal/repo"
)

const (
	defaultFinanceListLimit = 20
	maxFinanceListLimit     = 100
	financeOperationTimeout = 10 * time.Second
)

var ErrFinanceInvalidStatus = errors.New("invalid finance status filter")

type PayoutAdminService interface {
	AdminListPayouts(
		ctx context.Context,
		status string,
		limit int,
		offset int,
	) (*models.PayoutListResponse, error)
	AdminRefreshPayout(ctx context.Context, payoutID string) (*models.Payout, error)
}

type FinanceService struct {
	finance *repo.FinanceRepository
	payouts PayoutAdminService
}

func NewFinanceService(
	finance *repo.FinanceRepository,
	payouts PayoutAdminService,
) *FinanceService {
	return &FinanceService{finance: finance, payouts: payouts}
}

func (s *FinanceService) ListPaymentIntents(
	ctx context.Context,
	status string,
	limit int,
	offset int,
) (*models.PaymentIntentListResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, financeOperationTimeout)
	defer cancel()
	status = strings.ToLower(strings.TrimSpace(status))
	if status != "" && !isPaymentIntentStatus(status) {
		return nil, ErrFinanceInvalidStatus
	}
	limit, offset = normalizeFinancePagination(limit, offset)
	intents, err := s.finance.ListPaymentIntents(ctx, status, limit, offset)
	if err != nil {
		return nil, err
	}
	return &models.PaymentIntentListResponse{
		PaymentIntents: intents,
		Limit:          limit,
		Offset:         offset,
	}, nil
}

func (s *FinanceService) ListWebhookEvents(
	ctx context.Context,
	status string,
	limit int,
	offset int,
) (*models.WebhookEventListResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, financeOperationTimeout)
	defer cancel()
	status = strings.ToLower(strings.TrimSpace(status))
	if status != "" && !isWebhookEventStatus(status) {
		return nil, ErrFinanceInvalidStatus
	}
	limit, offset = normalizeFinancePagination(limit, offset)
	events, err := s.finance.ListWebhookEvents(ctx, status, limit, offset)
	if err != nil {
		return nil, err
	}
	return &models.WebhookEventListResponse{
		Webhooks: events,
		Limit:    limit,
		Offset:   offset,
	}, nil
}

func (s *FinanceService) Summary(ctx context.Context) (*models.FinanceSummary, error) {
	ctx, cancel := context.WithTimeout(ctx, financeOperationTimeout)
	defer cancel()
	intents, webhooks, payouts, err := s.finance.SummaryCounts(ctx)
	if err != nil {
		return nil, err
	}
	balances, err := s.finance.ListLedgerAccountBalances(ctx)
	if err != nil {
		return nil, err
	}
	return &models.FinanceSummary{
		PaymentIntentsByStatus: intents,
		WebhookEventsByStatus:  webhooks,
		PayoutsByStatus:        payouts,
		LedgerBalances:         balances,
	}, nil
}

func (s *FinanceService) AdminListPayouts(
	ctx context.Context,
	status string,
	limit int,
	offset int,
) (*models.PayoutListResponse, error) {
	return s.payouts.AdminListPayouts(ctx, status, limit, offset)
}

func (s *FinanceService) AdminRefreshPayout(
	ctx context.Context,
	payoutID string,
) (*models.Payout, error) {
	return s.payouts.AdminRefreshPayout(ctx, payoutID)
}

func normalizeFinancePagination(limit int, offset int) (int, int) {
	if limit <= 0 {
		limit = defaultFinanceListLimit
	}
	if limit > maxFinanceListLimit {
		limit = maxFinanceListLimit
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func isPaymentIntentStatus(status string) bool {
	switch status {
	case models.PaymentIntentStatusPending,
		models.PaymentIntentStatusProcessing,
		models.PaymentIntentStatusSucceeded,
		models.PaymentIntentStatusFailed,
		models.PaymentIntentStatusCancelled,
		models.PaymentIntentStatusExpired:
		return true
	default:
		return false
	}
}

func isWebhookEventStatus(status string) bool {
	switch status {
	case models.FlutterwaveWebhookStatusReceived,
		models.FlutterwaveWebhookStatusProcessing,
		models.FlutterwaveWebhookStatusProcessed,
		models.FlutterwaveWebhookStatusIgnored,
		models.FlutterwaveWebhookStatusFailed:
		return true
	default:
		return false
	}
}
