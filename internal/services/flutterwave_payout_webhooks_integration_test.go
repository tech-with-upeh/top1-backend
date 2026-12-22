package services

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"uuid"

	"top1/internal/models"
	"top1/internal/repo"
	"top1/internal/services/flutterwave"
)

func flutterwaveTransferWebhookPayload(
	t *testing.T,
	transferID int64,
	reference string,
	status string,
	nonce string,
) []byte {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"event": models.FlutterwaveEventTransferCompleted,
		"data": map[string]any{
			"id":        transferID,
			"reference": reference,
			"status":    status,
			"narration": nonce,
		},
	})
	if err != nil {
		t.Fatalf("marshal transfer webhook payload: %v", err)
	}
	return payload
}

func setupPayoutWebhookTest(
	t *testing.T,
	pool *repo.PayoutRepository,
	_ *repo.LedgerRepository,
) {
}

func TestIntegrationFlutterwaveTransferWebhookPayoutLifecycle(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	h := newFlutterwaveHarness(t)
	payoutProvider := &fakePayoutProvider{enabled: true}
	payoutService := NewPayoutService(
		repo.NewPayoutRepository(pool),
		h.ledgerRepo,
		h.ledgerService,
		payoutProvider,
		testPaymentsEncryptionKeyHex(),
		true,
		[]string{"NGN_BANK", "USD_BANK"},
		false,
		"",
	)
	h.service.SetPayoutReconciler(payoutService)

	createProcessingPayout := func(userID uuid.UUID, amount int64) (*models.Payout, int64) {
		t.Helper()
		transferID := flutterwaveTestTransactionID()
		payoutProvider.initiateFn = func(ctx context.Context, input flutterwave.InitiateTransferInput) (*flutterwave.TransferResult, error) {
			return &flutterwave.TransferResult{
				ID:          transferID,
				Reference:   input.Reference,
				Status:      "new",
				Currency:    input.Currency,
				AmountMinor: input.AmountMinor,
			}, nil
		}
		payout, created, err := payoutService.CreatePayout(
			ctx,
			userID.String(),
			amount,
			"NGN",
			"NGN_BANK",
			"044",
			"0690000031",
			"Test User",
			"webhook-"+uuid.New().String(),
		)
		if err != nil || !created || payout.Status != models.PayoutStatusProcessing {
			t.Fatalf("create processing payout = %+v, created %v, err %v", payout, created, err)
		}
		return payout, transferID
	}

	t.Run("successful transfer webhook marks payout paid once", func(t *testing.T) {
		userID := createLedgerTestUser(t, pool)
		creditAvailableWallet(t, ctx, h.ledgerRepo, h.ledgerService, userID, models.CurrencyNGN, 100000)
		payout, transferID := createProcessingPayout(userID, 20000)
		h.provider.setVerifyTransfer(func(ctx context.Context, id int64) (*flutterwave.TransferResult, error) {
			if id != transferID {
				return nil, flutterwave.ErrNotFound
			}
			return &flutterwave.TransferResult{
				ID:          transferID,
				Reference:   payout.ProviderReference,
				Status:      "SUCCESSFUL",
				Currency:    models.CurrencyNGN,
				AmountMinor: 20000,
				FeeMinor:    100,
			}, nil
		})
		feeStart := 0
		feeAccount, err := h.ledgerService.EnsureAccount(
			ctx,
			repo.ProviderFeeExpenseAccountKey(models.PaymentProviderFlutterwave, models.CurrencyNGN),
			models.LedgerAccountTypeProviderFeeExpense,
			models.CurrencyNGN,
			nil,
			nil,
		)
		if err != nil {
			t.Fatalf("ensure fee account: %v", err)
		}
		feeStart = int(accountBalance(t, pool, feeAccount.ID))

		payload := flutterwaveTransferWebhookPayload(t, transferID, payout.ProviderReference, "SUCCESSFUL", "transfer-paid")
		outcome, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash")
		if err != nil || outcome != models.FlutterwaveOutcomeQueued {
			t.Fatalf("HandleWebhook = %q, %v", outcome, err)
		}
		eventID := h.enqueuer.queued()[0].eventID
		if err := h.service.ProcessWebhook(ctx, eventID); err != nil {
			t.Fatalf("ProcessWebhook: %v", err)
		}
		event := getWebhookEvent(t, ctx, h, eventID)
		if event.Status != models.FlutterwaveWebhookStatusProcessed ||
			event.Outcome == nil || *event.Outcome != models.FlutterwaveOutcomePayoutPaid ||
			event.Attempts != 1 {
			t.Fatalf("processed transfer event = %+v", event)
		}
		paid, err := payoutService.GetPayout(ctx, userID.String(), payout.ID.String())
		if err != nil {
			t.Fatalf("GetPayout: %v", err)
		}
		if paid.Status != models.PayoutStatusPaid ||
			paid.CompletionLedgerTxID == nil ||
			paid.ReleaseLedgerTxID != nil ||
			paid.FeeMinor != 100 ||
			paid.CompletedAt == nil {
			t.Fatalf("paid payout = %+v", paid)
		}
		assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, 80000)
		if got := int(accountBalance(t, pool, feeAccount.ID)); got != feeStart+100 {
			t.Fatalf("provider fee expense = %d, want %d", got, feeStart+100)
		}
		if got := countLedgerTransactionsForKey(t, pool, "payout:complete:"+payout.ID.String()); got != 1 {
			t.Fatalf("completion ledger transactions = %d, want 1", got)
		}

		// A second distinct delivery for the same completed transfer is
		// acknowledged without changing the paid payout or balances.
		secondPayload := flutterwaveTransferWebhookPayload(t, transferID, payout.ProviderReference, "SUCCESSFUL", "transfer-paid-duplicate")
		if outcome, err := h.service.HandleWebhook(ctx, secondPayload, "test-webhook-hash"); err != nil || outcome != models.FlutterwaveOutcomeQueued {
			t.Fatalf("second HandleWebhook = %q, %v", outcome, err)
		}
		queued := h.enqueuer.queued()
		if err := h.service.ProcessWebhook(ctx, queued[len(queued)-1].eventID); err != nil {
			t.Fatalf("second ProcessWebhook: %v", err)
		}
		secondEvent := getWebhookEvent(t, ctx, h, queued[len(queued)-1].eventID)
		if secondEvent.Status != models.FlutterwaveWebhookStatusProcessed ||
			secondEvent.Outcome == nil || *secondEvent.Outcome != models.FlutterwaveOutcomePayoutAlreadyFinal {
			t.Fatalf("duplicate transfer event = %+v", secondEvent)
		}
		assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, 80000)
		if got := countLedgerTransactionsForKey(t, pool, "payout:complete:"+payout.ID.String()); got != 1 {
			t.Fatalf("completion ledger transactions after duplicate = %d, want 1", got)
		}
	})

	t.Run("failed transfer webhook releases reservation", func(t *testing.T) {
		userID := createLedgerTestUser(t, pool)
		creditAvailableWallet(t, ctx, h.ledgerRepo, h.ledgerService, userID, models.CurrencyNGN, 50000)
		payout, transferID := createProcessingPayout(userID, 15000)
		h.provider.setVerifyTransfer(func(ctx context.Context, id int64) (*flutterwave.TransferResult, error) {
			return &flutterwave.TransferResult{
				ID:          transferID,
				Reference:   payout.ProviderReference,
				Status:      "FAILED",
				Currency:    models.CurrencyNGN,
				AmountMinor: 15000,
			}, nil
		})
		payload := flutterwaveTransferWebhookPayload(t, transferID, payout.ProviderReference, "FAILED", "transfer-failed")
		if _, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash"); err != nil {
			t.Fatalf("HandleWebhook: %v", err)
		}
		queued := h.enqueuer.queued()
		eventID := queued[len(queued)-1].eventID
		if err := h.service.ProcessWebhook(ctx, eventID); err != nil {
			t.Fatalf("ProcessWebhook: %v", err)
		}
		event := getWebhookEvent(t, ctx, h, eventID)
		if event.Status != models.FlutterwaveWebhookStatusProcessed ||
			event.Outcome == nil || *event.Outcome != models.FlutterwaveOutcomePayoutFailed {
			t.Fatalf("failed transfer event = %+v", event)
		}
		failed, err := payoutService.GetPayout(ctx, userID.String(), payout.ID.String())
		if err != nil {
			t.Fatalf("GetPayout failed: %v", err)
		}
		if failed.Status != models.PayoutStatusFailed ||
			failed.ReleaseLedgerTxID == nil ||
			failed.CompletionLedgerTxID != nil ||
			failed.ProviderStatus == nil || *failed.ProviderStatus != "failed" {
			t.Fatalf("failed payout = %+v", failed)
		}
		assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, 50000)
		if got := countLedgerTransactionsForKey(t, pool, "payout:release:"+payout.ID.String()); got != 1 {
			t.Fatalf("release ledger transactions = %d, want 1", got)
		}
	})

	t.Run("unknown transfer webhook is ignored", func(t *testing.T) {
		transferID := flutterwaveTestTransactionID()
		reference := "unknown-transfer-" + uuid.New().String()
		h.provider.setVerifyTransfer(func(ctx context.Context, id int64) (*flutterwave.TransferResult, error) {
			return &flutterwave.TransferResult{
				ID:        transferID,
				Reference: reference,
				Status:    "FAILED",
				Currency:  models.CurrencyNGN,
			}, nil
		})
		payload := flutterwaveTransferWebhookPayload(t, transferID, reference, "FAILED", "unknown-transfer")
		if _, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash"); err != nil {
			t.Fatalf("HandleWebhook: %v", err)
		}
		queued := h.enqueuer.queued()
		eventID := queued[len(queued)-1].eventID
		if err := h.service.ProcessWebhook(ctx, eventID); err != nil {
			t.Fatalf("ProcessWebhook: %v", err)
		}
		event := getWebhookEvent(t, ctx, h, eventID)
		if event.Status != models.FlutterwaveWebhookStatusIgnored ||
			event.Outcome == nil || *event.Outcome != models.FlutterwaveOutcomeUnknownTransfer {
			t.Fatalf("unknown transfer event = %+v", event)
		}
	})

	t.Run("pending transfer verification retries then settles", func(t *testing.T) {
		userID := createLedgerTestUser(t, pool)
		creditAvailableWallet(t, ctx, h.ledgerRepo, h.ledgerService, userID, models.CurrencyNGN, 30000)
		payout, transferID := createProcessingPayout(userID, 10000)
		h.provider.setVerifyTransfer(func(ctx context.Context, id int64) (*flutterwave.TransferResult, error) {
			return &flutterwave.TransferResult{
				ID:          transferID,
				Reference:   payout.ProviderReference,
				Status:      "new",
				Currency:    models.CurrencyNGN,
				AmountMinor: 10000,
			}, nil
		})
		payload := flutterwaveTransferWebhookPayload(t, transferID, payout.ProviderReference, "SUCCESSFUL", "transfer-pending")
		if _, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash"); err != nil {
			t.Fatalf("HandleWebhook: %v", err)
		}
		queued := h.enqueuer.queued()
		eventID := queued[len(queued)-1].eventID
		if err := h.service.ProcessWebhook(ctx, eventID); !errors.Is(err, ErrFlutterwaveTransferPending) {
			t.Fatalf("pending transfer error = %v, want ErrFlutterwaveTransferPending", err)
		}
		event := getWebhookEvent(t, ctx, h, eventID)
		if event.Status != models.FlutterwaveWebhookStatusFailed || event.Attempts != 1 {
			t.Fatalf("pending transfer event = %+v", event)
		}
		assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, 20000)

		h.provider.setVerifyTransfer(func(ctx context.Context, id int64) (*flutterwave.TransferResult, error) {
			return &flutterwave.TransferResult{
				ID:          transferID,
				Reference:   payout.ProviderReference,
				Status:      "successful",
				Currency:    models.CurrencyNGN,
				AmountMinor: 10000,
			}, nil
		})
		if err := h.service.ProcessWebhook(ctx, eventID); err != nil {
			t.Fatalf("retry ProcessWebhook: %v", err)
		}
		event = getWebhookEvent(t, ctx, h, eventID)
		if event.Status != models.FlutterwaveWebhookStatusProcessed ||
			event.Attempts != 2 ||
			event.Outcome == nil || *event.Outcome != models.FlutterwaveOutcomePayoutPaid {
			t.Fatalf("settled transfer event = %+v", event)
		}
		paid, err := payoutService.GetPayout(ctx, userID.String(), payout.ID.String())
		if err != nil || paid.Status != models.PayoutStatusPaid {
			t.Fatalf("paid payout = %+v, err %v", paid, err)
		}
		assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, 20000)
	})

	t.Run("background reconciliation updates processing payout", func(t *testing.T) {
		userID := createLedgerTestUser(t, pool)
		creditAvailableWallet(t, ctx, h.ledgerRepo, h.ledgerService, userID, models.CurrencyNGN, 20000)
		payout, transferID := createProcessingPayout(userID, 5000)
		reconcileVerify := func(ctx context.Context, id int64) (*flutterwave.TransferResult, error) {
			if id != transferID {
				return nil, flutterwave.ErrNotFound
			}
			return &flutterwave.TransferResult{
				ID:          transferID,
				Reference:   payout.ProviderReference,
				Status:      "successful",
				Currency:    models.CurrencyNGN,
				AmountMinor: 5000,
			}, nil
		}
		h.provider.setVerifyTransfer(reconcileVerify)
		payoutProvider.verifyFn = reconcileVerify
		// Keep this test focused on its own payout even in the persistent
		// disposable test DB, where older processing rows may exist.
		if _, err := pool.Exec(ctx, `
			UPDATE payouts
			SET updated_at = CURRENT_TIMESTAMP
			WHERE status = 'processing' AND id <> $1
		`, ledgerTestPGUUID(payout.ID)); err != nil {
			t.Fatalf("refresh unrelated processing payouts: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			UPDATE payouts SET updated_at = CURRENT_TIMESTAMP - INTERVAL '1 minute'
			WHERE id = $1
		`, ledgerTestPGUUID(payout.ID)); err != nil {
			t.Fatalf("age processing payout: %v", err)
		}
		if _, err := payoutService.ReconcileProcessingPayouts(ctx); err != nil {
			t.Fatalf("ReconcileProcessingPayouts: %v", err)
		}
		paid, err := payoutService.GetPayout(ctx, userID.String(), payout.ID.String())
		if err != nil || paid.Status != models.PayoutStatusPaid {
			t.Fatalf("reconciled payout = %+v, err %v", paid, err)
		}
		assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, 15000)
	})
}

func TestIntegrationPayoutWebhookMismatchRejected(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	h := newFlutterwaveHarness(t)
	payoutProvider := &fakePayoutProvider{enabled: true}
	payoutService := NewPayoutService(
		repo.NewPayoutRepository(pool),
		h.ledgerRepo,
		h.ledgerService,
		payoutProvider,
		testPaymentsEncryptionKeyHex(),
		true,
		[]string{"NGN_BANK"},
		false,
		"",
	)
	h.service.SetPayoutReconciler(payoutService)
	userID := createLedgerTestUser(t, pool)
	creditAvailableWallet(t, ctx, h.ledgerRepo, h.ledgerService, userID, models.CurrencyNGN, 10000)
	transferID := flutterwaveTestTransactionID()
	payoutProvider.initiateFn = func(ctx context.Context, input flutterwave.InitiateTransferInput) (*flutterwave.TransferResult, error) {
		return &flutterwave.TransferResult{
			ID:          transferID,
			Reference:   input.Reference,
			Status:      "new",
			Currency:    input.Currency,
			AmountMinor: input.AmountMinor,
		}, nil
	}
	payout, _, err := payoutService.CreatePayout(
		ctx, userID.String(), 1000, "NGN", "NGN_BANK", "044", "0690000031", "Test User", "mismatch-"+uuid.New().String(),
	)
	if err != nil {
		t.Fatalf("CreatePayout: %v", err)
	}
	// Verified transfer returns a different reference than the webhook/payout.
	h.provider.setVerifyTransfer(func(ctx context.Context, id int64) (*flutterwave.TransferResult, error) {
		return &flutterwave.TransferResult{
			ID:        transferID,
			Reference: "wrong-reference",
			Status:    "successful",
			Currency:  models.CurrencyNGN,
		}, nil
	})
	payload := flutterwaveTransferWebhookPayload(t, transferID, payout.ProviderReference, "SUCCESSFUL", "mismatch")
	if _, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash"); err != nil {
		t.Fatalf("HandleWebhook: %v", err)
	}
	eventID := h.enqueuer.queued()[0].eventID
	if err := h.service.ProcessWebhook(ctx, eventID); !errors.Is(err, ErrFlutterwaveTransferMismatch) {
		t.Fatalf("mismatch error = %v, want ErrFlutterwaveTransferMismatch", err)
	}
	loaded, err := payoutService.GetPayout(ctx, userID.String(), payout.ID.String())
	if err != nil || loaded.Status != models.PayoutStatusProcessing {
		t.Fatalf("payout after mismatch = %+v, err %v", loaded, err)
	}
	event := getWebhookEvent(t, ctx, h, eventID)
	if event.Status != models.FlutterwaveWebhookStatusFailed ||
		event.LastError == nil || !strings.Contains(*event.LastError, "does not match") {
		t.Fatalf("mismatch event = %+v", event)
	}
}
