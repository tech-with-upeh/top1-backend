package services

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"top1/internal/models"
	"top1/internal/repo"
	"top1/internal/services/flutterwave"

	"github.com/jackc/pgx/v5/pgxpool"
)

type fakeFlutterwaveProvider struct {
	mu               sync.Mutex
	configured       bool
	hash             string
	verifyFn         func(context.Context, int64) (*flutterwave.TransactionVerification, error)
	verifyTransferFn func(context.Context, int64) (*flutterwave.TransferResult, error)
	calls            int
	transferCalls    int
}

func (f *fakeFlutterwaveProvider) WebhookConfigured() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.configured
}

func (f *fakeFlutterwaveProvider) VerifyWebhookHash(headerValue string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.configured && headerValue == f.hash
}

func (f *fakeFlutterwaveProvider) VerifyTransaction(
	ctx context.Context,
	transactionID int64,
) (*flutterwave.TransactionVerification, error) {
	f.mu.Lock()
	fn := f.verifyFn
	f.calls++
	f.mu.Unlock()

	if fn == nil {
		return nil, flutterwave.ErrNotFound
	}
	return fn(ctx, transactionID)
}

func (f *fakeFlutterwaveProvider) setVerify(
	fn func(context.Context, int64) (*flutterwave.TransactionVerification, error),
) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.verifyFn = fn
}

func (f *fakeFlutterwaveProvider) VerifyTransfer(
	ctx context.Context,
	transferID int64,
) (*flutterwave.TransferResult, error) {
	f.mu.Lock()
	fn := f.verifyTransferFn
	f.transferCalls++
	f.mu.Unlock()
	if fn == nil {
		return nil, flutterwave.ErrNotFound
	}
	return fn(ctx, transferID)
}

func (f *fakeFlutterwaveProvider) setVerifyTransfer(
	fn func(context.Context, int64) (*flutterwave.TransferResult, error),
) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.verifyTransferFn = fn
}

type enqueuedFlutterwaveWebhook struct {
	eventID string
	attempt int32
}

type fakeFlutterwaveEnqueuer struct {
	mu         sync.Mutex
	err        error
	unique     map[string]bool
	enqueued   []enqueuedFlutterwaveWebhook
	totalCalls int
}

func (f *fakeFlutterwaveEnqueuer) EnqueueFlutterwaveWebhook(
	ctx context.Context,
	eventID string,
	attempt int32,
) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.totalCalls++
	if f.err != nil {
		return f.err
	}
	if f.unique == nil {
		f.unique = map[string]bool{}
	}
	key := fmt.Sprintf("%s:%d", eventID, attempt)
	if !f.unique[key] {
		f.unique[key] = true
		f.enqueued = append(f.enqueued, enqueuedFlutterwaveWebhook{
			eventID: eventID,
			attempt: attempt,
		})
	}
	return nil
}

func (f *fakeFlutterwaveEnqueuer) setError(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

func (f *fakeFlutterwaveEnqueuer) queued() []enqueuedFlutterwaveWebhook {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]enqueuedFlutterwaveWebhook(nil), f.enqueued...)
}

type flutterwaveTestHarness struct {
	pool          *pgxpool.Pool
	payments      *repo.FlutterwaveRepository
	ledgerRepo    *repo.LedgerRepository
	ledgerService *LedgerService
	provider      *fakeFlutterwaveProvider
	enqueuer      *fakeFlutterwaveEnqueuer
	service       *FlutterwaveWebhookService
}

func newFlutterwaveHarness(t *testing.T) *flutterwaveTestHarness {
	t.Helper()
	pool := ledgerTestPool(t)

	provider := &fakeFlutterwaveProvider{
		configured: true,
		hash:       "test-webhook-hash",
	}
	enqueuer := &fakeFlutterwaveEnqueuer{}
	ledgerRepo := repo.NewLedgerRepository(pool)
	ledgerService := NewLedgerService(ledgerRepo)
	payments := repo.NewFlutterwaveRepository(pool)

	return &flutterwaveTestHarness{
		pool:          pool,
		payments:      payments,
		ledgerRepo:    ledgerRepo,
		ledgerService: ledgerService,
		provider:      provider,
		enqueuer:      enqueuer,
		service: NewFlutterwaveWebhookService(
			payments,
			ledgerRepo,
			ledgerService,
			provider,
			enqueuer,
		),
	}
}

func createFlutterwaveTestIntent(
	t *testing.T,
	ctx context.Context,
	h *flutterwaveTestHarness,
	userID uuid.UUID,
	currency string,
	amountMinor int64,
) *models.PaymentIntent {
	t.Helper()
	txRef := "top1-test-" + uuid.New().String()
	intent, err := h.payments.CreatePaymentIntent(ctx, &models.PaymentIntent{
		UserID:      userID,
		TxRef:       txRef,
		Currency:    currency,
		AmountMinor: amountMinor,
	})
	if err != nil {
		t.Fatalf("create payment intent: %v", err)
	}
	return intent
}

var flutterwaveTestTxSeq atomic.Int64

// flutterwaveTestTransactionID returns a positive int64 transaction id unique
// across test runs so persistent test databases never hit unique constraints.
func flutterwaveTestTransactionID() int64 {
	return time.Now().UnixNano() + flutterwaveTestTxSeq.Add(1)
}

func successfulFlutterwaveVerification(
	intent *models.PaymentIntent,
	transactionID int64,
) *flutterwave.TransactionVerification {
	return &flutterwave.TransactionVerification{
		ID:          transactionID,
		TxRef:       intent.TxRef,
		FlwRef:      fmt.Sprintf("FLW-%d", transactionID),
		Status:      "successful",
		Currency:    strings.ToUpper(intent.Currency),
		AmountMinor: intent.AmountMinor,
		PaymentType: "card",
	}
}

func flutterwaveChargePayload(
	t *testing.T,
	transactionID int64,
	txRef string,
	status string,
	currency string,
	nonce string,
) []byte {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"event": models.FlutterwaveEventChargeCompleted,
		"data": map[string]any{
			"id":        transactionID,
			"tx_ref":    txRef,
			"status":    status,
			"currency":  currency,
			"amount":    100,
			"narration": nonce,
		},
	})
	if err != nil {
		t.Fatalf("marshal webhook payload: %v", err)
	}
	return payload
}

func webhookPayloadHash(raw []byte) string {
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

func countWebhookEventsByPayloadHash(
	t *testing.T,
	pool *pgxpool.Pool,
	raw []byte,
) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5e9)
	defer cancel()

	var count int
	if err := pool.QueryRow(
		ctx,
		`SELECT count(*) FROM flutterwave_webhook_events WHERE payload_hash = $1`,
		webhookPayloadHash(raw),
	).Scan(&count); err != nil {
		t.Fatalf("count webhook events: %v", err)
	}
	return count
}

func countLedgerTransactionsForKey(
	t *testing.T,
	pool *pgxpool.Pool,
	key string,
) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5e9)
	defer cancel()

	var count int
	if err := pool.QueryRow(
		ctx,
		`SELECT count(*) FROM ledger_transactions WHERE idempotency_key = $1`,
		key,
	).Scan(&count); err != nil {
		t.Fatalf("count ledger transactions: %v", err)
	}
	return count
}

func assertWalletBalance(
	t *testing.T,
	ctx context.Context,
	service *LedgerService,
	userID uuid.UUID,
	currency string,
	pending int64,
	available int64,
) {
	t.Helper()
	response, err := service.WalletSummaries(ctx, userID.String())
	if err != nil {
		t.Fatalf("WalletSummaries: %v", err)
	}
	for _, wallet := range response.Wallets {
		if wallet.Currency != currency {
			continue
		}
		if wallet.PendingBalanceMinor != pending ||
			wallet.AvailableBalanceMinor != available ||
			wallet.TotalBalanceMinor != pending+available {
			t.Fatalf("%s wallet = pending %d available %d total %d, want pending %d available %d",
				currency,
				wallet.PendingBalanceMinor,
				wallet.AvailableBalanceMinor,
				wallet.TotalBalanceMinor,
				pending,
				available,
			)
		}
		return
	}
	t.Fatalf("wallet %s not found", currency)
}

func clearingBalanceStart(
	t *testing.T,
	ctx context.Context,
	h *flutterwaveTestHarness,
	currency string,
) int64 {
	t.Helper()
	clearing, err := h.ledgerService.EnsureAccount(
		ctx,
		repo.ProviderClearingAccountKey(models.PaymentProviderFlutterwave, currency),
		models.LedgerAccountTypeProviderClearing,
		currency,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("ensure clearing account: %v", err)
	}
	return accountBalance(t, h.pool, clearing.ID)
}

func getWebhookEvent(
	t *testing.T,
	ctx context.Context,
	h *flutterwaveTestHarness,
	eventID string,
) *models.FlutterwaveWebhookEvent {
	t.Helper()
	parsed, err := uuid.Parse(eventID)
	if err != nil {
		t.Fatalf("parse event id: %v", err)
	}
	event, err := h.payments.GetWebhookEventByID(ctx, parsed)
	if err != nil {
		t.Fatalf("get webhook event: %v", err)
	}
	return event
}

func TestIntegrationFlutterwaveWebhookIntakeAndCredit(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	h := newFlutterwaveHarness(t)

	userID := createLedgerTestUser(t, pool)
	const amount int64 = 12500
	transactionID := flutterwaveTestTransactionID()
	intent := createFlutterwaveTestIntent(t, ctx, h, userID, models.CurrencyNGN, amount)
	clearingStart := clearingBalanceStart(t, ctx, h, models.CurrencyNGN)

	h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
		if id != transactionID {
			return nil, flutterwave.ErrNotFound
		}
		return successfulFlutterwaveVerification(intent, transactionID), nil
	})

	payload := flutterwaveChargePayload(
		t, transactionID, intent.TxRef, "successful", "NGN", "event-one",
	)

	outcome, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash")
	if err != nil {
		t.Fatalf("HandleWebhook: %v", err)
	}
	if outcome != models.FlutterwaveOutcomeQueued {
		t.Fatalf("outcome = %q, want queued", outcome)
	}

	queued := h.enqueuer.queued()
	if len(queued) != 1 || queued[0].attempt != 0 {
		t.Fatalf("queued webhooks = %+v", queued)
	}
	eventID := queued[0].eventID

	event := getWebhookEvent(t, ctx, h, eventID)
	if event.Status != models.FlutterwaveWebhookStatusReceived ||
		event.EventType != models.FlutterwaveEventChargeCompleted ||
		event.ProviderTransactionID == nil ||
		*event.ProviderTransactionID != fmt.Sprintf("%d", transactionID) ||
		event.ProviderTxRef == nil ||
		*event.ProviderTxRef != intent.TxRef {
		t.Fatalf("archived event = %+v", event)
	}

	// Exact redelivery is acknowledged and does not create another row or task.
	duplicateOutcome, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash")
	if err != nil {
		t.Fatalf("duplicate HandleWebhook: %v", err)
	}
	if duplicateOutcome != "duplicate" {
		t.Fatalf("duplicate outcome = %q", duplicateOutcome)
	}
	if countWebhookEventsByPayloadHash(t, pool, payload) != 1 {
		t.Fatal("duplicate delivery created another webhook event row")
	}
	if len(h.enqueuer.queued()) != 1 {
		t.Fatalf("duplicate delivery enqueued another unique task: %+v", h.enqueuer.queued())
	}

	// Bad hash is rejected before writing anything, even for a fresh payload.
	badHashPayload := flutterwaveChargePayload(
		t, transactionID, intent.TxRef, "successful", "NGN", "bad-hash",
	)
	if _, err := h.service.HandleWebhook(ctx, badHashPayload, "wrong-hash"); !errors.Is(err, ErrInvalidWebhookSignature) {
		t.Fatalf("bad hash error = %v", err)
	}
	if _, err := h.service.HandleWebhook(ctx, badHashPayload, ""); !errors.Is(err, ErrInvalidWebhookSignature) {
		t.Fatalf("missing hash error = %v", err)
	}
	if countWebhookEventsByPayloadHash(t, pool, badHashPayload) != 0 {
		t.Fatal("invalid hash delivery was archived")
	}

	// Malformed payloads are rejected with a bad request sentinel.
	malformed := []byte(`{"event":"charge.completed","data":{"tx_ref":"missing-id","id":0}}`)
	if _, err := h.service.HandleWebhook(ctx, malformed, "test-webhook-hash"); !errors.Is(err, ErrInvalidWebhookPayload) {
		t.Fatalf("malformed payload error = %v", err)
	}
	if countWebhookEventsByPayloadHash(t, pool, malformed) != 0 {
		t.Fatal("malformed payload was archived")
	}
	for _, raw := range [][]byte{
		[]byte(`not json`),
		[]byte(`{"data":{"id":1}}`),
		[]byte(`{"event":"charge.completed","data":[]}`),
		[]byte(`{"event":"charge.completed","data":{"id":1,"tx_ref":""}}`),
	} {
		if _, err := h.service.HandleWebhook(ctx, raw, "test-webhook-hash"); !errors.Is(err, ErrInvalidWebhookPayload) {
			t.Fatalf("payload %q error = %v", raw, err)
		}
	}

	// Unsupported events are archived as ignored and never queued.
	unsupported := []byte(fmt.Sprintf(`{"event":"refund.completed","data":{"id":55,"tx_ref":"x-%s"}}`, uuid.New().String()))
	unknownOutcome, err := h.service.HandleWebhook(ctx, unsupported, "test-webhook-hash")
	if err != nil {
		t.Fatalf("unsupported HandleWebhook: %v", err)
	}
	if unknownOutcome != models.FlutterwaveOutcomeUnsupportedEvent {
		t.Fatalf("unsupported outcome = %q", unknownOutcome)
	}
	if len(h.enqueuer.queued()) != 1 {
		t.Fatal("unsupported event was queued")
	}
	if again, err := h.service.HandleWebhook(ctx, unsupported, "test-webhook-hash"); err != nil || again != "duplicate" {
		t.Fatalf("duplicate unsupported delivery = %q, %v", again, err)
	}
	ignoredEvent, _, err := h.payments.RecordWebhookEvent(ctx, repo.CreateWebhookEventParams{
		PayloadHash: webhookPayloadHash(unsupported),
		EventType:   "refund.completed",
		Payload:     unsupported,
		Status:      models.FlutterwaveWebhookStatusIgnored,
	})
	if err != nil {
		t.Fatalf("lookup unsupported event: %v", err)
	}
	if ignoredEvent.Status != models.FlutterwaveWebhookStatusIgnored ||
		ignoredEvent.Outcome == nil ||
		*ignoredEvent.Outcome != models.FlutterwaveOutcomeUnsupportedEvent ||
		ignoredEvent.ProcessedAt == nil {
		t.Fatalf("ignored event = %+v", ignoredEvent)
	}

	// Processing verifies the transaction and credits the pending wallet.
	if err := h.service.ProcessWebhook(ctx, eventID); err != nil {
		t.Fatalf("ProcessWebhook: %v", err)
	}

	event = getWebhookEvent(t, ctx, h, eventID)
	if event.Status != models.FlutterwaveWebhookStatusProcessed ||
		event.Outcome == nil ||
		*event.Outcome != models.FlutterwaveOutcomeCredited ||
		event.Attempts != 1 ||
		event.ProcessedAt == nil ||
		event.LastError != nil {
		t.Fatalf("processed event = %+v", event)
	}

	intent, err = h.payments.GetPaymentIntentByTxRef(ctx, intent.TxRef)
	if err != nil {
		t.Fatalf("reload intent: %v", err)
	}
	if intent.Status != models.PaymentIntentStatusSucceeded ||
		intent.ProviderTransactionID == nil ||
		*intent.ProviderTransactionID != fmt.Sprintf("%d", transactionID) ||
		intent.ProviderStatus == nil ||
		*intent.ProviderStatus != "successful" ||
		intent.SucceededAt == nil {
		t.Fatalf("succeeded intent = %+v", intent)
	}

	assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, amount)

	clearing, err := h.ledgerService.EnsureAccount(
		ctx,
		repo.ProviderClearingAccountKey(models.PaymentProviderFlutterwave, models.CurrencyNGN),
		models.LedgerAccountTypeProviderClearing,
		models.CurrencyNGN,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("ensure clearing account: %v", err)
	}
	if got := accountBalance(t, pool, clearing.ID); got != clearingStart+amount {
		t.Fatalf("clearing balance = %d, want %d", got, clearingStart+amount)
	}

	ledgerKey := "flutterwave:charge:intent:" + intent.ID.String()
	if got := countLedgerTransactionsForKey(t, pool, ledgerKey); got != 1 {
		t.Fatalf("ledger transactions for intent key = %d, want 1", got)
	}

	transactions, err := h.ledgerService.WalletTransactions(
		ctx, userID.String(), models.CurrencyNGN, 20, 0,
	)
	if err != nil {
		t.Fatalf("WalletTransactions: %v", err)
	}
	if len(transactions.Transactions) != 1 {
		t.Fatalf("wallet transactions = %d, want 1", len(transactions.Transactions))
	}
	entry := transactions.Transactions[0]
	if entry.AmountMinor != amount ||
		entry.Direction != models.LedgerDirectionCredit ||
		entry.WalletBucket != models.WalletBucketAvailable ||
		entry.Status != "settled" ||
		entry.Type != "wallet_topup" ||
		entry.PaymentMethod != "card" ||
		!strings.Contains(entry.Description, intent.TxRef) {
		t.Fatalf("wallet entry = %+v", entry)
	}

	// Re-running a completed event is a no-op and does not double credit.
	if err := h.service.ProcessWebhook(ctx, eventID); err != nil {
		t.Fatalf("repeat ProcessWebhook: %v", err)
	}
	assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, amount)

	// A second delivery with a changed body still verifies the provider
	// transaction and resolves to the already-succeeded intent without credit.
	secondPayload := flutterwaveChargePayload(
		t, transactionID, intent.TxRef, "successful", "NGN", "event-two",
	)
	if outcome, err := h.service.HandleWebhook(ctx, secondPayload, "test-webhook-hash"); err != nil ||
		outcome != models.FlutterwaveOutcomeQueued {
		t.Fatalf("second event intake = %q, %v", outcome, err)
	}
	queued = h.enqueuer.queued()
	if len(queued) != 2 {
		t.Fatalf("queued after second event = %+v", queued)
	}
	secondEventID := queued[1].eventID
	if err := h.service.ProcessWebhook(ctx, secondEventID); err != nil {
		t.Fatalf("ProcessWebhook second event: %v", err)
	}
	secondEvent := getWebhookEvent(t, ctx, h, secondEventID)
	if secondEvent.Status != models.FlutterwaveWebhookStatusProcessed ||
		secondEvent.Outcome == nil ||
		*secondEvent.Outcome != models.FlutterwaveOutcomeAlreadySucceeded {
		t.Fatalf("second event = %+v", secondEvent)
	}
	assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, amount)
	if got := countLedgerTransactionsForKey(t, pool, ledgerKey); got != 1 {
		t.Fatalf("ledger transactions after second event = %d, want 1", got)
	}
}

func TestIntegrationFlutterwaveWebhookRetriesAndRejections(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()

	t.Run("enqueue failure recovers on provider redelivery", func(t *testing.T) {
		h := newFlutterwaveHarness(t)
		userID := createLedgerTestUser(t, pool)
		intent := createFlutterwaveTestIntent(t, ctx, h, userID, models.CurrencyNGN, 5000)
		transactionID := flutterwaveTestTransactionID()
		h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
			return successfulFlutterwaveVerification(intent, transactionID), nil
		})

		payload := flutterwaveChargePayload(
			t, transactionID, intent.TxRef, "successful", "NGN", "enqueue-retry",
		)
		h.enqueuer.setError(errors.New("redis unavailable"))
		if _, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash"); err == nil {
			t.Fatal("HandleWebhook should fail when enqueue fails")
		}
		if len(h.enqueuer.queued()) != 0 {
			t.Fatal("failed enqueue was recorded")
		}
		if countWebhookEventsByPayloadHash(t, pool, payload) != 1 {
			t.Fatal("event was not archived before enqueue failure")
		}

		h.enqueuer.setError(nil)
		outcome, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash")
		if err != nil || outcome != "duplicate" {
			t.Fatalf("redelivery = %q, %v", outcome, err)
		}
		queued := h.enqueuer.queued()
		if len(queued) != 1 {
			t.Fatalf("queued after recovery = %+v", queued)
		}
		if err := h.service.ProcessWebhook(ctx, queued[0].eventID); err != nil {
			t.Fatalf("ProcessWebhook: %v", err)
		}
		assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, 5000)
	})

	t.Run("amount mismatch fails then retries without double credit", func(t *testing.T) {
		h := newFlutterwaveHarness(t)
		userID := createLedgerTestUser(t, pool)
		const amount int64 = 10000
		intent := createFlutterwaveTestIntent(t, ctx, h, userID, models.CurrencyNGN, amount)
		transactionID := flutterwaveTestTransactionID()
		ledgerKey := "flutterwave:charge:intent:" + intent.ID.String()
		clearingStart := clearingBalanceStart(t, ctx, h, models.CurrencyNGN)

		h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
			verification := successfulFlutterwaveVerification(intent, transactionID)
			verification.AmountMinor = amount - 1
			verification.Currency = "USD"
			return verification, nil
		})

		payload := flutterwaveChargePayload(
			t, transactionID, intent.TxRef, "successful", "NGN", "mismatch",
		)
		if _, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash"); err != nil {
			t.Fatalf("HandleWebhook: %v", err)
		}
		eventID := h.enqueuer.queued()[0].eventID

		err := h.service.ProcessWebhook(ctx, eventID)
		if !errors.Is(err, ErrFlutterwavePaymentMismatch) {
			t.Fatalf("mismatch ProcessWebhook error = %v", err)
		}

		event := getWebhookEvent(t, ctx, h, eventID)
		if event.Status != models.FlutterwaveWebhookStatusFailed ||
			event.Attempts != 1 ||
			event.Outcome != nil ||
			event.LastError == nil ||
			!strings.Contains(*event.LastError, "does not match") {
			t.Fatalf("failed mismatch event = %+v", event)
		}
		if countLedgerTransactionsForKey(t, pool, ledgerKey) != 0 {
			t.Fatal("mismatched payment posted to the ledger")
		}
		loaded, err := h.payments.GetPaymentIntentByTxRef(ctx, intent.TxRef)
		if err != nil {
			t.Fatalf("reload intent: %v", err)
		}
		if loaded.Status != models.PaymentIntentStatusPending || loaded.ProviderTransactionID != nil {
			t.Fatalf("intent changed after mismatch: %+v", loaded)
		}
		assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, 0)

		// Fix the verified record; a retry of the same failed event succeeds.
		h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
			return successfulFlutterwaveVerification(intent, transactionID), nil
		})
		if err := h.service.ProcessWebhook(ctx, eventID); err != nil {
			t.Fatalf("retry ProcessWebhook: %v", err)
		}
		event = getWebhookEvent(t, ctx, h, eventID)
		if event.Status != models.FlutterwaveWebhookStatusProcessed ||
			event.Attempts != 2 ||
			event.Outcome == nil ||
			*event.Outcome != models.FlutterwaveOutcomeCredited ||
			event.LastError != nil {
			t.Fatalf("retried event = %+v", event)
		}
		assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, amount)
		if countLedgerTransactionsForKey(t, pool, ledgerKey) != 1 {
			t.Fatal("retried payment did not post exactly once")
		}
		clearing, err := h.ledgerService.EnsureAccount(
			ctx,
			repo.ProviderClearingAccountKey(models.PaymentProviderFlutterwave, models.CurrencyNGN),
			models.LedgerAccountTypeProviderClearing,
			models.CurrencyNGN,
			nil,
			nil,
		)
		if err != nil {
			t.Fatalf("ensure clearing account: %v", err)
		}
		if got := accountBalance(t, pool, clearing.ID); got != clearingStart+amount {
			t.Fatalf("clearing balance = %d, want %d", got, clearingStart+amount)
		}
	})

	t.Run("currency mismatch is rejected", func(t *testing.T) {
		h := newFlutterwaveHarness(t)
		userID := createLedgerTestUser(t, pool)
		intent := createFlutterwaveTestIntent(t, ctx, h, userID, models.CurrencyNGN, 7500)
		transactionID := flutterwaveTestTransactionID()
		ledgerKey := "flutterwave:charge:intent:" + intent.ID.String()
		h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
			verification := successfulFlutterwaveVerification(intent, transactionID)
			verification.Currency = "USD"
			return verification, nil
		})

		payload := flutterwaveChargePayload(
			t, transactionID, intent.TxRef, "successful", "USD", "currency-mismatch",
		)
		if _, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash"); err != nil {
			t.Fatalf("HandleWebhook: %v", err)
		}
		eventID := h.enqueuer.queued()[0].eventID
		if err := h.service.ProcessWebhook(ctx, eventID); !errors.Is(err, ErrFlutterwavePaymentMismatch) {
			t.Fatalf("currency mismatch error = %v", err)
		}
		if countLedgerTransactionsForKey(t, pool, ledgerKey) != 0 {
			t.Fatal("currency mismatch posted to the ledger")
		}
		assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, 0)
	})

	t.Run("pending provider status retries then settles", func(t *testing.T) {
		h := newFlutterwaveHarness(t)
		userID := createLedgerTestUser(t, pool)
		const amount int64 = 8000
		intent := createFlutterwaveTestIntent(t, ctx, h, userID, models.CurrencyNGN, amount)
		transactionID := flutterwaveTestTransactionID()
		h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
			verification := successfulFlutterwaveVerification(intent, transactionID)
			verification.Status = "pending"
			return verification, nil
		})

		payload := flutterwaveChargePayload(
			t, transactionID, intent.TxRef, "pending", "NGN", "pending",
		)
		if _, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash"); err != nil {
			t.Fatalf("HandleWebhook: %v", err)
		}
		eventID := h.enqueuer.queued()[0].eventID
		if err := h.service.ProcessWebhook(ctx, eventID); !errors.Is(err, ErrFlutterwavePaymentPending) {
			t.Fatalf("pending error = %v", err)
		}
		event := getWebhookEvent(t, ctx, h, eventID)
		if event.Status != models.FlutterwaveWebhookStatusFailed || event.Attempts != 1 {
			t.Fatalf("pending event = %+v", event)
		}
		assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, 0)

		h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
			return successfulFlutterwaveVerification(intent, transactionID), nil
		})
		if err := h.service.ProcessWebhook(ctx, eventID); err != nil {
			t.Fatalf("settled ProcessWebhook: %v", err)
		}
		event = getWebhookEvent(t, ctx, h, eventID)
		if event.Status != models.FlutterwaveWebhookStatusProcessed ||
			event.Attempts != 2 ||
			event.Outcome == nil ||
			*event.Outcome != models.FlutterwaveOutcomeCredited {
			t.Fatalf("settled event = %+v", event)
		}
		assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, amount)
	})

	t.Run("provider error retries then settles", func(t *testing.T) {
		h := newFlutterwaveHarness(t)
		userID := createLedgerTestUser(t, pool)
		const amount int64 = 4000
		intent := createFlutterwaveTestIntent(t, ctx, h, userID, models.CurrencyNGN, amount)
		transactionID := flutterwaveTestTransactionID()
		h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
			return nil, flutterwave.ErrProviderUnavailable
		})

		payload := flutterwaveChargePayload(
			t, transactionID, intent.TxRef, "successful", "NGN", "provider-error",
		)
		if _, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash"); err != nil {
			t.Fatalf("HandleWebhook: %v", err)
		}
		eventID := h.enqueuer.queued()[0].eventID
		if err := h.service.ProcessWebhook(ctx, eventID); !errors.Is(err, flutterwave.ErrProviderUnavailable) {
			t.Fatalf("provider error = %v", err)
		}
		event := getWebhookEvent(t, ctx, h, eventID)
		if event.Status != models.FlutterwaveWebhookStatusFailed || event.Attempts != 1 {
			t.Fatalf("provider error event = %+v", event)
		}

		h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
			return successfulFlutterwaveVerification(intent, transactionID), nil
		})
		if err := h.service.ProcessWebhook(ctx, eventID); err != nil {
			t.Fatalf("retry ProcessWebhook: %v", err)
		}
		assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, amount)
	})

	t.Run("failed payment marks intent failed and late success is not credited", func(t *testing.T) {
		h := newFlutterwaveHarness(t)
		userID := createLedgerTestUser(t, pool)
		const amount int64 = 6000
		intent := createFlutterwaveTestIntent(t, ctx, h, userID, models.CurrencyNGN, amount)
		transactionID := flutterwaveTestTransactionID()
		ledgerKey := "flutterwave:charge:intent:" + intent.ID.String()
		h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
			verification := successfulFlutterwaveVerification(intent, transactionID)
			verification.Status = "failed"
			return verification, nil
		})

		payload := flutterwaveChargePayload(
			t, transactionID, intent.TxRef, "failed", "NGN", "failed",
		)
		if _, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash"); err != nil {
			t.Fatalf("HandleWebhook: %v", err)
		}
		eventID := h.enqueuer.queued()[0].eventID
		if err := h.service.ProcessWebhook(ctx, eventID); err != nil {
			t.Fatalf("ProcessWebhook: %v", err)
		}
		event := getWebhookEvent(t, ctx, h, eventID)
		if event.Status != models.FlutterwaveWebhookStatusProcessed ||
			event.Outcome == nil ||
			*event.Outcome != models.FlutterwaveOutcomePaymentFailed {
			t.Fatalf("failed payment event = %+v", event)
		}
		loaded, err := h.payments.GetPaymentIntentByTxRef(ctx, intent.TxRef)
		if err != nil {
			t.Fatalf("reload intent: %v", err)
		}
		if loaded.Status != models.PaymentIntentStatusFailed ||
			loaded.ProviderTransactionID == nil ||
			*loaded.ProviderTransactionID != fmt.Sprintf("%d", transactionID) ||
			loaded.FailureReason == nil {
			t.Fatalf("failed intent = %+v", loaded)
		}
		if countLedgerTransactionsForKey(t, pool, ledgerKey) != 0 {
			t.Fatal("failed payment posted to the ledger")
		}
		assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, 0)

		// Even if a later verification claims success, the failed intent is not
		// payable and the ledger stays untouched.
		h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
			return successfulFlutterwaveVerification(intent, transactionID), nil
		})
		latePayload := flutterwaveChargePayload(
			t, transactionID, intent.TxRef, "successful", "NGN", "late-success",
		)
		if _, err := h.service.HandleWebhook(ctx, latePayload, "test-webhook-hash"); err != nil {
			t.Fatalf("late HandleWebhook: %v", err)
		}
		queued := h.enqueuer.queued()
		if len(queued) != 2 {
			t.Fatalf("queued after late success = %+v", queued)
		}
		if err := h.service.ProcessWebhook(ctx, queued[1].eventID); err != nil {
			t.Fatalf("late ProcessWebhook: %v", err)
		}
		lateEvent := getWebhookEvent(t, ctx, h, queued[1].eventID)
		if lateEvent.Status != models.FlutterwaveWebhookStatusIgnored ||
			lateEvent.Outcome == nil ||
			*lateEvent.Outcome != models.FlutterwaveOutcomeIntentNotPayable {
			t.Fatalf("late event = %+v", lateEvent)
		}
		if countLedgerTransactionsForKey(t, pool, ledgerKey) != 0 {
			t.Fatal("late success on failed intent posted to the ledger")
		}
		assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, 0)
	})

	t.Run("unknown tx_ref is archived without credit", func(t *testing.T) {
		h := newFlutterwaveHarness(t)
		userID := createLedgerTestUser(t, pool)
		transactionID := flutterwaveTestTransactionID()
		const unknownTxRef = "top1-unknown-ref"
		h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
			return &flutterwave.TransactionVerification{
				ID:          transactionID,
				TxRef:       unknownTxRef,
				Status:      "successful",
				Currency:    "NGN",
				AmountMinor: 5000,
			}, nil
		})

		payload := flutterwaveChargePayload(
			t, transactionID, unknownTxRef, "successful", "NGN", "unknown-ref",
		)
		if _, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash"); err != nil {
			t.Fatalf("HandleWebhook: %v", err)
		}
		eventID := h.enqueuer.queued()[0].eventID
		if err := h.service.ProcessWebhook(ctx, eventID); err != nil {
			t.Fatalf("ProcessWebhook: %v", err)
		}
		event := getWebhookEvent(t, ctx, h, eventID)
		if event.Status != models.FlutterwaveWebhookStatusIgnored ||
			event.Outcome == nil ||
			*event.Outcome != models.FlutterwaveOutcomeUnknownTxRef {
			t.Fatalf("unknown ref event = %+v", event)
		}
		assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, 0)
	})

	t.Run("verified tx_ref must match webhook tx_ref", func(t *testing.T) {
		h := newFlutterwaveHarness(t)
		userID := createLedgerTestUser(t, pool)
		intent := createFlutterwaveTestIntent(t, ctx, h, userID, models.CurrencyNGN, 3000)
		transactionID := flutterwaveTestTransactionID()
		h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
			verification := successfulFlutterwaveVerification(intent, transactionID)
			verification.TxRef = "different-ref"
			return verification, nil
		})
		payload := flutterwaveChargePayload(
			t, transactionID, intent.TxRef, "successful", "NGN", "ref-mismatch",
		)
		if _, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash"); err != nil {
			t.Fatalf("HandleWebhook: %v", err)
		}
		eventID := h.enqueuer.queued()[0].eventID
		if err := h.service.ProcessWebhook(ctx, eventID); !errors.Is(err, ErrFlutterwavePaymentMismatch) {
			t.Fatalf("ref mismatch error = %v", err)
		}
		event := getWebhookEvent(t, ctx, h, eventID)
		if event.Status != models.FlutterwaveWebhookStatusFailed {
			t.Fatalf("ref mismatch event = %+v", event)
		}
	})

	t.Run("unconfigured webhook returns not configured", func(t *testing.T) {
		h := newFlutterwaveHarness(t)
		h.provider.configured = false
		payload := flutterwaveChargePayload(
			t, 910009, "top1-any-ref", "successful", "NGN", "unconfigured",
		)
		if _, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash"); !errors.Is(err, ErrWebhookNotConfigured) {
			t.Fatalf("unconfigured error = %v", err)
		}
		if countWebhookEventsByPayloadHash(t, pool, payload) != 0 {
			t.Fatal("unconfigured delivery was archived")
		}
	})
}

func TestIntegrationFlutterwaveWebhookConcurrentProcessingCreditsOnce(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	h := newFlutterwaveHarness(t)

	userID := createLedgerTestUser(t, pool)
	const amount int64 = 30000
	transactionID := flutterwaveTestTransactionID()
	intent := createFlutterwaveTestIntent(t, ctx, h, userID, models.CurrencyNGN, amount)
	ledgerKey := "flutterwave:charge:intent:" + intent.ID.String()
	clearingStart := clearingBalanceStart(t, ctx, h, models.CurrencyNGN)

	h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
		return successfulFlutterwaveVerification(intent, transactionID), nil
	})

	firstPayload := flutterwaveChargePayload(
		t, transactionID, intent.TxRef, "successful", "NGN", "concurrent-one",
	)
	secondPayload := flutterwaveChargePayload(
		t, transactionID, intent.TxRef, "successful", "NGN", "concurrent-two",
	)
	for _, payload := range [][]byte{firstPayload, secondPayload} {
		if _, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash"); err != nil {
			t.Fatalf("HandleWebhook: %v", err)
		}
	}
	queued := h.enqueuer.queued()
	if len(queued) != 2 {
		t.Fatalf("queued = %+v, want 2", queued)
	}

	eventIDs := []string{queued[0].eventID, queued[0].eventID, queued[1].eventID}
	errs := make([]error, len(eventIDs))
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i, eventID := range eventIDs {
		wg.Add(1)
		go func(index int, id string) {
			defer wg.Done()
			<-start
			errs[index] = h.service.ProcessWebhook(ctx, id)
		}(i, eventID)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent ProcessWebhook[%d] error: %v", i, err)
		}
	}

	assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, amount)
	if got := countLedgerTransactionsForKey(t, pool, ledgerKey); got != 1 {
		t.Fatalf("ledger transactions after concurrent processing = %d, want 1", got)
	}

	clearing, err := h.ledgerService.EnsureAccount(
		ctx,
		repo.ProviderClearingAccountKey(models.PaymentProviderFlutterwave, models.CurrencyNGN),
		models.LedgerAccountTypeProviderClearing,
		models.CurrencyNGN,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("ensure clearing account: %v", err)
	}
	if got := accountBalance(t, pool, clearing.ID); got != clearingStart+amount {
		t.Fatalf("clearing balance = %d, want %d", got, clearingStart+amount)
	}

	loaded, err := h.payments.GetPaymentIntentByTxRef(ctx, intent.TxRef)
	if err != nil {
		t.Fatalf("reload intent: %v", err)
	}
	if loaded.Status != models.PaymentIntentStatusSucceeded ||
		loaded.ProviderTransactionID == nil ||
		*loaded.ProviderTransactionID != fmt.Sprintf("%d", transactionID) {
		t.Fatalf("intent after concurrency = %+v", loaded)
	}

	for _, eventID := range []string{queued[0].eventID, queued[1].eventID} {
		event := getWebhookEvent(t, ctx, h, eventID)
		if event.Status != models.FlutterwaveWebhookStatusProcessed {
			t.Fatalf("event %s status = %q, want processed", eventID, event.Status)
		}
	}
}
