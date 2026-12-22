package repo

import (
	"context"
	"top1/internal/db/sqlc"
	"top1/internal/models"

	"github.com/jackc/pgx/v5/pgxpool"
)

type FinanceRepository struct {
	pool    *pgxpool.Pool
	queries *sqlc.Queries
}

func NewFinanceRepository(pool *pgxpool.Pool) *FinanceRepository {
	return &FinanceRepository{
		pool:    pool,
		queries: sqlc.New(pool),
	}
}

func (r *FinanceRepository) ListPaymentIntents(
	ctx context.Context,
	status string,
	limit int,
	offset int,
) ([]models.PaymentIntent, error) {
	rows, err := r.queries.ListPaymentIntentsAdmin(ctx, sqlc.ListPaymentIntentsAdminParams{
		Column1: status,
		Limit:   int32(limit),
		Offset:  int32(offset),
	})
	if err != nil {
		return nil, err
	}
	intents := make([]models.PaymentIntent, 0, len(rows))
	for _, row := range rows {
		intents = append(intents, mapPaymentIntent(row))
	}
	return intents, nil
}

func (r *FinanceRepository) ListWebhookEvents(
	ctx context.Context,
	status string,
	limit int,
	offset int,
) ([]models.FlutterwaveWebhookEvent, error) {
	rows, err := r.queries.ListFlutterwaveWebhookEventsAdmin(
		ctx,
		sqlc.ListFlutterwaveWebhookEventsAdminParams{
			Column1: status,
			Limit:   int32(limit),
			Offset:  int32(offset),
		},
	)
	if err != nil {
		return nil, err
	}
	events := make([]models.FlutterwaveWebhookEvent, 0, len(rows))
	for _, row := range rows {
		events = append(events, mapFlutterwaveWebhookEvent(row))
	}
	return events, nil
}

func (r *FinanceRepository) SummaryCounts(
	ctx context.Context,
) (map[string]int64, map[string]int64, map[string]int64, error) {
	intentRows, err := r.queries.CountPaymentIntentsByStatus(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	webhookRows, err := r.queries.CountFlutterwaveWebhookEventsByStatus(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	payoutRows, err := r.queries.CountPayoutsByStatus(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	intents := make(map[string]int64, len(intentRows))
	for _, row := range intentRows {
		intents[row.Status] = row.Count
	}
	webhooks := make(map[string]int64, len(webhookRows))
	for _, row := range webhookRows {
		webhooks[row.Status] = row.Count
	}
	payouts := make(map[string]int64, len(payoutRows))
	for _, row := range payoutRows {
		payouts[row.Status] = row.Count
	}
	return intents, webhooks, payouts, nil
}

func (r *FinanceRepository) ListLedgerAccountBalances(
	ctx context.Context,
) ([]models.LedgerAccountBalanceSummary, error) {
	rows, err := r.queries.ListLedgerAccountBalances(ctx)
	if err != nil {
		return nil, err
	}
	balances := make([]models.LedgerAccountBalanceSummary, 0, len(rows))
	for _, row := range rows {
		balances = append(balances, models.LedgerAccountBalanceSummary{
			AccountType:       row.AccountType,
			Currency:          row.Currency,
			AccountCount:      row.AccountCount,
			TotalBalanceMinor: row.TotalBalanceMinor,
		})
	}
	return balances, nil
}
