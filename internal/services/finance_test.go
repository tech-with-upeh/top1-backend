package services

import (
	"context"
	"errors"
	"testing"

	"top1/internal/repo"
)

func TestIntegrationFinanceListingsAndSummary(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	ledgerRepo := repo.NewLedgerRepository(pool)
	ledgerService := NewLedgerService(ledgerRepo)
	payoutService := NewPayoutService(
		repo.NewPayoutRepository(pool),
		ledgerRepo,
		ledgerService,
		&fakePayoutProvider{enabled: false},
		testPaymentsEncryptionKeyHex(),
		false,
		nil,
		false,
		"",
	)
	financeService := NewFinanceService(repo.NewFinanceRepository(pool), payoutService)

	intents, err := financeService.ListPaymentIntents(ctx, "pending", 5, 0)
	if err != nil {
		t.Fatalf("ListPaymentIntents: %v", err)
	}
	if intents.Limit != 5 || intents.Offset != 0 {
		t.Fatalf("payment intent pagination = %d/%d", intents.Limit, intents.Offset)
	}
	for _, intent := range intents.PaymentIntents {
		if intent.Status != "pending" {
			t.Fatalf("pending filter returned status %q", intent.Status)
		}
	}
	if _, err := financeService.ListPaymentIntents(ctx, "bogus", 5, 0); !errors.Is(err, ErrFinanceInvalidStatus) {
		t.Fatalf("invalid intent status error = %v, want ErrFinanceInvalidStatus", err)
	}

	webhooks, err := financeService.ListWebhookEvents(ctx, "", 5, 0)
	if err != nil {
		t.Fatalf("ListWebhookEvents: %v", err)
	}
	if webhooks.Limit != 5 || webhooks.Webhooks == nil {
		t.Fatalf("webhook list = %+v", webhooks)
	}
	if _, err := financeService.ListWebhookEvents(ctx, "bogus", 5, 0); !errors.Is(err, ErrFinanceInvalidStatus) {
		t.Fatalf("invalid webhook status error = %v, want ErrFinanceInvalidStatus", err)
	}

	payouts, err := financeService.AdminListPayouts(ctx, "", 5, 0)
	if err != nil {
		t.Fatalf("AdminListPayouts: %v", err)
	}
	if payouts.Limit != 5 || payouts.Payouts == nil {
		t.Fatalf("payout list = %+v", payouts)
	}

	summary, err := financeService.Summary(ctx)
	if err != nil {
		t.Fatalf("Summary: %v", err)
	}
	if summary.PaymentIntentsByStatus == nil ||
		summary.WebhookEventsByStatus == nil ||
		summary.PayoutsByStatus == nil ||
		len(summary.LedgerBalances) == 0 {
		t.Fatalf("summary = %+v", summary)
	}
}
