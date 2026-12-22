package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"top1/internal/models"
	"top1/internal/repo"
	"top1/internal/services/flutterwave"

	"github.com/jackc/pgx/v5/pgxpool"
)

type fakeCheckoutProvider struct {
	enabled bool
	mu      sync.Mutex
	calls   int
	inputs  []flutterwave.InitializeCheckoutInput
	initFn  func(context.Context, flutterwave.InitializeCheckoutInput) (*flutterwave.CheckoutSession, error)
}

func (f *fakeCheckoutProvider) Enabled() bool {
	return f != nil && f.enabled
}

func (f *fakeCheckoutProvider) InitializeCheckout(
	ctx context.Context,
	input flutterwave.InitializeCheckoutInput,
) (*flutterwave.CheckoutSession, error) {
	f.mu.Lock()
	f.calls++
	f.inputs = append(f.inputs, input)
	fn := f.initFn
	f.mu.Unlock()

	if fn != nil {
		return fn(ctx, input)
	}
	return &flutterwave.CheckoutSession{
		Link:    "https://checkout.flutterwave.com/v3/hosted/pay/default",
		Message: "Hosted Link",
	}, nil
}

func (f *fakeCheckoutProvider) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakeCheckoutProvider) recordedInputs() []flutterwave.InitializeCheckoutInput {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]flutterwave.InitializeCheckoutInput(nil), f.inputs...)
}

const testFlutterwaveRedirectURL = "http://localhost:3000/wallet/topup/complete"

func newPaymentIntentTestService(
	pool *pgxpool.Pool,
	provider PaymentIntentCheckoutProvider,
	redirectURL string,
) (*PaymentIntentService, *repo.FlutterwaveRepository) {
	payments := repo.NewFlutterwaveRepository(pool)
	authRepo := repo.NewAuthRepository(pool)
	return NewPaymentIntentService(payments, authRepo, provider, redirectURL), payments
}

func TestIntegrationPaymentIntentCreateValidationAndIdempotency(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	provider := &fakeCheckoutProvider{enabled: true}
	service, payments := newPaymentIntentTestService(pool, provider, testFlutterwaveRedirectURL)
	userID := createVirtualAccountTestUser(t, pool, "Ada", "Lovelace", "+2348012345678")

	if _, _, err := service.CreatePaymentIntent(ctx, "bad-user", 5000, "NGN", ""); !errors.Is(err, ErrPaymentIntentInvalidUserID) {
		t.Fatalf("invalid user error = %v, want ErrPaymentIntentInvalidUserID", err)
	}
	for _, amount := range []int64{0, -1, PaymentIntentMinAmountMinor - 1, PaymentIntentMaxAmountMinor + 1} {
		if _, _, err := service.CreatePaymentIntent(ctx, userID.String(), amount, "NGN", ""); !errors.Is(err, ErrPaymentIntentInvalidAmount) {
			t.Fatalf("amount %d error = %v, want ErrPaymentIntentInvalidAmount", amount, err)
		}
	}
	if _, _, err := service.CreatePaymentIntent(ctx, userID.String(), 5000, "GBP", ""); !errors.Is(err, ErrPaymentIntentUnsupportedCurrency) {
		t.Fatalf("GBP error = %v, want ErrPaymentIntentUnsupportedCurrency", err)
	}
	for _, key := range []string{
		strings.Repeat("k", maxPaymentIntentIdempotencyKeyLen+1),
		"has space",
		"has\nnewline",
	} {
		if _, _, err := service.CreatePaymentIntent(ctx, userID.String(), 5000, "NGN", key); !errors.Is(err, ErrPaymentIntentInvalidIdempotency) {
			t.Fatalf("idempotency key %q error = %v, want ErrPaymentIntentInvalidIdempotency", key, err)
		}
	}
	if provider.callCount() != 0 {
		t.Fatalf("create called provider %d times, want 0", provider.callCount())
	}

	intent, created, err := service.CreatePaymentIntent(
		ctx,
		userID.String(),
		PaymentIntentMinAmountMinor,
		"",
		"",
	)
	if err != nil {
		t.Fatalf("CreatePaymentIntent minimal: %v", err)
	}
	if !created {
		t.Fatal("minimal intent created = false, want true")
	}
	if intent.UserID != userID ||
		intent.Provider != models.PaymentProviderFlutterwave ||
		intent.Currency != models.CurrencyNGN ||
		intent.AmountMinor != PaymentIntentMinAmountMinor ||
		intent.Status != models.PaymentIntentStatusPending ||
		intent.CheckoutURL != nil ||
		intent.ClientIdempotencyKey != nil ||
		!strings.HasPrefix(intent.TxRef, "top1-topup-") {
		t.Fatalf("minimal intent = %+v", intent)
	}

	// The single wallet is nationality-based: an NG user cannot create a USD
	// intent, while a US-national user gets a USD base wallet/intent.
	if _, _, err := service.CreatePaymentIntent(ctx, userID.String(), 5000, "usd", ""); !errors.Is(err, ErrPaymentIntentUnsupportedCurrency) {
		t.Fatalf("NG user USD error = %v, want ErrPaymentIntentUnsupportedCurrency", err)
	}
	usUserID := createLedgerTestUserWithNationality(t, pool, "US")
	usdIntent, created, err := service.CreatePaymentIntent(ctx, usUserID.String(), 5000, "usd", "")
	if err != nil || !created {
		t.Fatalf("USD create = %+v, created %v, err %v", usdIntent, created, err)
	}
	if usdIntent.Currency != models.CurrencyUSD || usdIntent.AmountMinor != 5000 {
		t.Fatalf("USD intent = %+v", usdIntent)
	}
	other, created, err := service.CreatePaymentIntent(ctx, userID.String(), 5000, "ngn", "")
	if err != nil || !created {
		t.Fatalf("second unkeyed create = %+v, created %v, err %v", other, created, err)
	}
	if other.ID == intent.ID {
		t.Fatal("unkeyed create reused an existing intent")
	}

	key := "customer-checkout-" + uuid.New().String()
	first, created, err := service.CreatePaymentIntent(ctx, userID.String(), 12500, "NGN", key)
	if err != nil || !created {
		t.Fatalf("keyed create = %+v, created %v, err %v", first, created, err)
	}
	if first.ClientIdempotencyKey == nil || *first.ClientIdempotencyKey != key {
		t.Fatalf("stored idempotency key = %+v", first.ClientIdempotencyKey)
	}
	replayed, created, err := service.CreatePaymentIntent(ctx, userID.String(), 12500, "ngn", key)
	if err != nil {
		t.Fatalf("keyed replay: %v", err)
	}
	if created || replayed.ID != first.ID || replayed.TxRef != first.TxRef {
		t.Fatalf("replayed intent = %+v, created %v, want %s", replayed, created, first.ID)
	}
	if _, _, err := service.CreatePaymentIntent(ctx, userID.String(), 12600, "NGN", key); !errors.Is(err, ErrPaymentIntentIdempotencyConflict) {
		t.Fatalf("idempotency conflict error = %v, want ErrPaymentIntentIdempotencyConflict", err)
	}

	// Concurrent requests with the same key converge on one intent.
	concurrentKey := "concurrent-" + uuid.New().String()
	type createResult struct {
		intent  *models.PaymentIntent
		created bool
		err     error
	}
	results := make([]createResult, 2)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			createdIntent, wasCreated, err := service.CreatePaymentIntent(
				ctx,
				userID.String(),
				9000,
				"NGN",
				concurrentKey,
			)
			results[index] = createResult{intent: createdIntent, created: wasCreated, err: err}
		}(i)
	}
	close(start)
	wg.Wait()
	for i, result := range results {
		if result.err != nil {
			t.Fatalf("concurrent create[%d] error: %v", i, result.err)
		}
	}
	if results[0].intent.ID != results[1].intent.ID {
		t.Fatalf("concurrent creates produced different intents: %s vs %s",
			results[0].intent.ID, results[1].intent.ID)
	}
	if results[0].created == results[1].created {
		t.Fatalf("concurrent create created flags = %v/%v, want one true one false",
			results[0].created, results[1].created)
	}
	stored, err := payments.GetPaymentIntentByUserAndIdempotencyKey(ctx, userID, concurrentKey)
	if err != nil {
		t.Fatalf("load concurrent idempotent intent: %v", err)
	}
	if stored.ID != results[0].intent.ID {
		t.Fatalf("stored concurrent intent = %s, want %s", stored.ID, results[0].intent.ID)
	}

	// The same idempotency key is scoped to one user.
	otherUserID := createVirtualAccountTestUser(t, pool, "Grace", "Hopper", "")
	otherUserIntent, created, err := service.CreatePaymentIntent(
		ctx,
		otherUserID.String(),
		12500,
		"NGN",
		key,
	)
	if err != nil || !created {
		t.Fatalf("other user create = %+v, created %v, err %v", otherUserIntent, created, err)
	}
	if otherUserIntent.ID == first.ID || otherUserIntent.UserID != otherUserID {
		t.Fatalf("other user intent = %+v", otherUserIntent)
	}
	if provider.callCount() != 0 {
		t.Fatalf("create called provider %d times, want 0", provider.callCount())
	}
}

func TestIntegrationPaymentIntentCheckoutLifecycleAndWebhookCredit(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	h := newFlutterwaveHarness(t)
	provider := &fakeCheckoutProvider{enabled: true}
	service, _ := newPaymentIntentTestService(pool, provider, testFlutterwaveRedirectURL)
	userID := createVirtualAccountTestUser(t, pool, "Ada", "Lovelace", "+2348012345678")

	const amount int64 = 25075
	intent, created, err := service.CreatePaymentIntent(
		ctx,
		userID.String(),
		amount,
		"NGN",
		"checkout-flow-"+uuid.New().String(),
	)
	if err != nil || !created {
		t.Fatalf("create intent = %+v, created %v, err %v", intent, created, err)
	}

	checkoutURL := "https://checkout.flutterwave.com/v3/hosted/pay/" + uuid.New().String()
	provider.initFn = func(ctx context.Context, input flutterwave.InitializeCheckoutInput) (*flutterwave.CheckoutSession, error) {
		return &flutterwave.CheckoutSession{Link: checkoutURL, Message: "Hosted Link"}, nil
	}

	initialized, err := service.InitializePaymentCheckout(ctx, userID.String(), intent.ID.String())
	if err != nil {
		t.Fatalf("InitializePaymentCheckout: %v", err)
	}
	if initialized.CheckoutURL == nil || *initialized.CheckoutURL != checkoutURL ||
		initialized.CheckoutInitializedAt == nil ||
		initialized.CheckoutInitializingAt != nil ||
		initialized.CheckoutLastError != nil ||
		initialized.Status != models.PaymentIntentStatusPending {
		t.Fatalf("initialized intent = %+v", initialized)
	}
	if provider.callCount() != 1 {
		t.Fatalf("provider calls = %d, want 1", provider.callCount())
	}
	inputs := provider.recordedInputs()
	input := inputs[0]
	if input.TxRef != intent.TxRef ||
		input.AmountMinor != amount ||
		input.Currency != models.CurrencyNGN ||
		input.RedirectURL != testFlutterwaveRedirectURL ||
		input.CustomerEmail != fmt.Sprintf("va-test-%s@example.com", userID.String()) ||
		input.CustomerName != "Ada Lovelace" ||
		input.CustomerPhone != "+2348012345678" ||
		input.Title != "Top1 wallet top-up" ||
		input.Description != "Fund your Top1 wallet" ||
		input.PaymentOptions != flutterwave.DefaultCheckoutPaymentOptions {
		t.Fatalf("provider input = %+v", input)
	}
	if input.Meta["payment_intent_id"] != intent.ID.String() ||
		input.Meta["user_id"] != userID.String() {
		t.Fatalf("provider meta = %#v", input.Meta)
	}

	// Repeating initialization returns the same stored link without another
	// provider call.
	reused, err := service.InitializePaymentCheckout(ctx, userID.String(), intent.ID.String())
	if err != nil {
		t.Fatalf("reuse InitializePaymentCheckout: %v", err)
	}
	if reused.CheckoutURL == nil || *reused.CheckoutURL != checkoutURL {
		t.Fatalf("reused checkout = %+v", reused)
	}
	if provider.callCount() != 1 {
		t.Fatalf("provider calls after reuse = %d, want 1", provider.callCount())
	}

	// Ownership and ID validation.
	otherUserID := createVirtualAccountTestUser(t, pool, "Grace", "Hopper", "")
	if _, err := service.GetPaymentIntent(ctx, otherUserID.String(), intent.ID.String()); !errors.Is(err, ErrPaymentIntentNotFound) {
		t.Fatalf("other user get error = %v, want ErrPaymentIntentNotFound", err)
	}
	if _, err := service.InitializePaymentCheckout(ctx, otherUserID.String(), intent.ID.String()); !errors.Is(err, ErrPaymentIntentNotFound) {
		t.Fatalf("other user checkout error = %v, want ErrPaymentIntentNotFound", err)
	}
	if _, err := service.GetPaymentIntent(ctx, userID.String(), "not-a-uuid"); !errors.Is(err, ErrPaymentIntentInvalidID) {
		t.Fatalf("bad intent id error = %v, want ErrPaymentIntentInvalidID", err)
	}
	if _, err := service.GetPaymentIntent(ctx, "bad-user", intent.ID.String()); !errors.Is(err, ErrPaymentIntentInvalidUserID) {
		t.Fatalf("bad user id error = %v, want ErrPaymentIntentInvalidUserID", err)
	}
	if _, err := service.GetPaymentIntent(ctx, userID.String(), uuid.New().String()); !errors.Is(err, ErrPaymentIntentNotFound) {
		t.Fatalf("missing intent error = %v, want ErrPaymentIntentNotFound", err)
	}
	if provider.callCount() != 1 {
		t.Fatalf("unauthorized checkout called provider: calls = %d", provider.callCount())
	}

	// Verified webhook credits the pending wallet and updates the intent that
	// the status endpoint returns.
	transactionID := flutterwaveTestTransactionID()
	transactionIDText := fmt.Sprintf("%d", transactionID)
	clearingStart := clearingBalanceStart(t, ctx, h, models.CurrencyNGN)
	h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
		if id != transactionID {
			return nil, flutterwave.ErrNotFound
		}
		return &flutterwave.TransactionVerification{
			ID:          transactionID,
			TxRef:       intent.TxRef,
			FlwRef:      "FLW-" + transactionIDText,
			Status:      "successful",
			Currency:    models.CurrencyNGN,
			AmountMinor: amount,
			PaymentType: "card",
		}, nil
	})
	payload := flutterwaveChargePayload(
		t,
		transactionID,
		intent.TxRef,
		"successful",
		"NGN",
		"topup-checkout-credit",
	)
	if outcome, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash"); err != nil ||
		outcome != models.FlutterwaveOutcomeQueued {
		t.Fatalf("HandleWebhook = %q, %v", outcome, err)
	}
	eventID := h.enqueuer.queued()[0].eventID
	if err := h.service.ProcessWebhook(ctx, eventID); err != nil {
		t.Fatalf("ProcessWebhook: %v", err)
	}

	completed, err := service.GetPaymentIntent(ctx, userID.String(), intent.ID.String())
	if err != nil {
		t.Fatalf("GetPaymentIntent after credit: %v", err)
	}
	if completed.Status != models.PaymentIntentStatusSucceeded ||
		completed.ProviderTransactionID == nil || *completed.ProviderTransactionID != transactionIDText ||
		completed.SucceededAt == nil ||
		completed.CheckoutURL == nil || *completed.CheckoutURL != checkoutURL {
		t.Fatalf("completed intent = %+v", completed)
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
		t.Fatalf("ensure clearing: %v", err)
	}
	if got := accountBalance(t, pool, clearing.ID); got != clearingStart+amount {
		t.Fatalf("clearing balance = %d, want %d", got, clearingStart+amount)
	}
	if got := countLedgerTransactionsForKey(t, pool, "flutterwave:charge:intent:"+intent.ID.String()); got != 1 {
		t.Fatalf("intent ledger transactions = %d, want 1", got)
	}
	if _, err := service.InitializePaymentCheckout(ctx, userID.String(), intent.ID.String()); !errors.Is(err, ErrPaymentIntentNotPayable) {
		t.Fatalf("initialize succeeded intent error = %v, want ErrPaymentIntentNotPayable", err)
	}
	if provider.callCount() != 1 {
		t.Fatalf("initialize succeeded intent called provider: calls = %d", provider.callCount())
	}
}

func TestIntegrationPaymentIntentCheckoutConcurrentInitialization(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	provider := &fakeCheckoutProvider{enabled: true}
	service, _ := newPaymentIntentTestService(pool, provider, testFlutterwaveRedirectURL)
	userID := createVirtualAccountTestUser(t, pool, "Barbara", "Liskov", "")

	intent, _, err := service.CreatePaymentIntent(ctx, userID.String(), 15000, "NGN", "")
	if err != nil {
		t.Fatalf("create intent: %v", err)
	}

	started := make(chan struct{})
	release := make(chan struct{})
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()
	link := "https://checkout.flutterwave.com/v3/hosted/pay/concurrent-" + uuid.New().String()
	provider.initFn = func(ctx context.Context, input flutterwave.InitializeCheckoutInput) (*flutterwave.CheckoutSession, error) {
		close(started)
		select {
		case <-release:
			return &flutterwave.CheckoutSession{Link: link}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	type result struct {
		intent *models.PaymentIntent
		err    error
	}
	firstDone := make(chan result, 1)
	go func() {
		initialized, err := service.InitializePaymentCheckout(ctx, userID.String(), intent.ID.String())
		firstDone <- result{intent: initialized, err: err}
	}()

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("first checkout initialization did not reach provider")
	}

	if _, err := service.InitializePaymentCheckout(ctx, userID.String(), intent.ID.String()); !errors.Is(err, ErrPaymentIntentCheckoutInProgress) {
		t.Fatalf("concurrent initialization error = %v, want ErrPaymentIntentCheckoutInProgress", err)
	}
	if provider.callCount() != 1 {
		t.Fatalf("provider calls while initializing = %d, want 1", provider.callCount())
	}
	inProgress, err := service.GetPaymentIntent(ctx, userID.String(), intent.ID.String())
	if err != nil {
		t.Fatalf("get in-progress intent: %v", err)
	}
	if inProgress.CheckoutURL != nil || inProgress.CheckoutInitializingAt == nil {
		t.Fatalf("in-progress intent = %+v", inProgress)
	}

	close(release)
	released = true
	var first result
	select {
	case first = <-firstDone:
	case <-time.After(5 * time.Second):
		t.Fatal("first checkout initialization did not finish")
	}
	if first.err != nil {
		t.Fatalf("first initialization error: %v", first.err)
	}
	if first.intent.CheckoutURL == nil || *first.intent.CheckoutURL != link {
		t.Fatalf("first initialized intent = %+v", first.intent)
	}

	again, err := service.InitializePaymentCheckout(ctx, userID.String(), intent.ID.String())
	if err != nil || again.CheckoutURL == nil || *again.CheckoutURL != link {
		t.Fatalf("post-concurrency reuse = %+v, %v", again, err)
	}
	if provider.callCount() != 1 {
		t.Fatalf("provider calls after reuse = %d, want 1", provider.callCount())
	}
}

func TestIntegrationPaymentIntentCheckoutFailuresAndConfiguration(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	userID := createVirtualAccountTestUser(t, pool, "Katherine", "Johnson", "")

	t.Run("provider failure records error and retry succeeds", func(t *testing.T) {
		provider := &fakeCheckoutProvider{enabled: true}
		service, _ := newPaymentIntentTestService(pool, provider, testFlutterwaveRedirectURL)
		intent, _, err := service.CreatePaymentIntent(ctx, userID.String(), 8000, "NGN", "")
		if err != nil {
			t.Fatalf("create intent: %v", err)
		}
		provider.initFn = func(ctx context.Context, input flutterwave.InitializeCheckoutInput) (*flutterwave.CheckoutSession, error) {
			return nil, errors.New("flutterwave: provider unavailable: raw upstream detail")
		}
		if _, err := service.InitializePaymentCheckout(ctx, userID.String(), intent.ID.String()); !errors.Is(err, ErrPaymentIntentCheckoutProviderFailed) {
			t.Fatalf("provider failure error = %v, want ErrPaymentIntentCheckoutProviderFailed", err)
		}
		failed, err := service.GetPaymentIntent(ctx, userID.String(), intent.ID.String())
		if err != nil {
			t.Fatalf("get failed intent: %v", err)
		}
		if failed.CheckoutURL != nil ||
			failed.CheckoutInitializingAt != nil ||
			failed.CheckoutInitializedAt != nil ||
			failed.CheckoutLastError == nil ||
			!strings.Contains(*failed.CheckoutLastError, "provider unavailable") {
			t.Fatalf("intent after provider failure = %+v", failed)
		}
		if provider.callCount() != 1 {
			t.Fatalf("provider calls = %d, want 1", provider.callCount())
		}

		link := "https://checkout.flutterwave.com/v3/hosted/pay/retry-" + uuid.New().String()
		provider.initFn = func(ctx context.Context, input flutterwave.InitializeCheckoutInput) (*flutterwave.CheckoutSession, error) {
			return &flutterwave.CheckoutSession{Link: link}, nil
		}
		if _, err := service.InitializePaymentCheckout(ctx, userID.String(), intent.ID.String()); err != nil {
			t.Fatalf("retry InitializePaymentCheckout: %v", err)
		}
		retried, err := service.GetPaymentIntent(ctx, userID.String(), intent.ID.String())
		if err != nil {
			t.Fatalf("get retried intent: %v", err)
		}
		if retried.CheckoutURL == nil || *retried.CheckoutURL != link ||
			retried.CheckoutLastError != nil ||
			retried.CheckoutInitializedAt == nil ||
			retried.CheckoutInitializingAt != nil {
			t.Fatalf("intent after retry = %+v", retried)
		}
		if provider.callCount() != 2 {
			t.Fatalf("provider calls after retry = %d, want 2", provider.callCount())
		}

		// Invalid provider returns are rejected and can also be retried.
		second, _, err := service.CreatePaymentIntent(ctx, userID.String(), 9000, "NGN", "")
		if err != nil {
			t.Fatalf("create second intent: %v", err)
		}
		provider.initFn = func(ctx context.Context, input flutterwave.InitializeCheckoutInput) (*flutterwave.CheckoutSession, error) {
			return &flutterwave.CheckoutSession{Link: "http://insecure.example/pay"}, nil
		}
		if _, err := service.InitializePaymentCheckout(ctx, userID.String(), second.ID.String()); !errors.Is(err, ErrPaymentIntentCheckoutProviderFailed) {
			t.Fatalf("invalid link error = %v, want ErrPaymentIntentCheckoutProviderFailed", err)
		}
		failed, err = service.GetPaymentIntent(ctx, userID.String(), second.ID.String())
		if err != nil {
			t.Fatalf("get second failed intent: %v", err)
		}
		if failed.CheckoutURL != nil || failed.CheckoutLastError == nil {
			t.Fatalf("second intent after invalid link = %+v", failed)
		}
	})

	t.Run("not configured or bad redirect does not claim or call provider", func(t *testing.T) {
		provider := &fakeCheckoutProvider{enabled: false}
		service, _ := newPaymentIntentTestService(pool, provider, testFlutterwaveRedirectURL)
		intent, _, err := service.CreatePaymentIntent(ctx, userID.String(), 7000, "NGN", "")
		if err != nil {
			t.Fatalf("create intent: %v", err)
		}
		if _, err := service.InitializePaymentCheckout(ctx, userID.String(), intent.ID.String()); !errors.Is(err, ErrPaymentIntentCheckoutNotConfigured) {
			t.Fatalf("disabled provider error = %v, want ErrPaymentIntentCheckoutNotConfigured", err)
		}
		if provider.callCount() != 0 {
			t.Fatalf("disabled provider called %d times", provider.callCount())
		}
		unchanged, err := service.GetPaymentIntent(ctx, userID.String(), intent.ID.String())
		if err != nil {
			t.Fatalf("get unchanged intent: %v", err)
		}
		if unchanged.CheckoutURL != nil || unchanged.CheckoutInitializingAt != nil || unchanged.CheckoutLastError != nil {
			t.Fatalf("disabled provider modified intent = %+v", unchanged)
		}

		for _, redirect := range []string{"", "ftp://bad.example/path", "https:///missing-host"} {
			enabledProvider := &fakeCheckoutProvider{enabled: true}
			badRedirectService, _ := newPaymentIntentTestService(pool, enabledProvider, redirect)
			if _, err := badRedirectService.InitializePaymentCheckout(ctx, userID.String(), intent.ID.String()); !errors.Is(err, ErrPaymentIntentCheckoutNotConfigured) {
				t.Fatalf("redirect %q error = %v, want ErrPaymentIntentCheckoutNotConfigured", redirect, err)
			}
			if enabledProvider.callCount() != 0 {
				t.Fatalf("redirect %q called provider %d times", redirect, enabledProvider.callCount())
			}
		}

		// Provider-level ErrNotConfigured is mapped and leaves the intent
		// retryable.
		provider.enabled = true
		provider.initFn = func(ctx context.Context, input flutterwave.InitializeCheckoutInput) (*flutterwave.CheckoutSession, error) {
			return nil, flutterwave.ErrNotConfigured
		}
		if _, err := service.InitializePaymentCheckout(ctx, userID.String(), intent.ID.String()); !errors.Is(err, ErrPaymentIntentCheckoutNotConfigured) {
			t.Fatalf("provider not-configured error = %v, want ErrPaymentIntentCheckoutNotConfigured", err)
		}
		after, err := service.GetPaymentIntent(ctx, userID.String(), intent.ID.String())
		if err != nil {
			t.Fatalf("get intent after provider not-configured: %v", err)
		}
		if after.CheckoutURL != nil || after.CheckoutInitializingAt != nil || after.CheckoutLastError == nil {
			t.Fatalf("intent after provider not-configured = %+v", after)
		}
	})

	t.Run("non-payable intent is rejected", func(t *testing.T) {
		provider := &fakeCheckoutProvider{enabled: true}
		service, payments := newPaymentIntentTestService(pool, provider, testFlutterwaveRedirectURL)
		intent, _, err := service.CreatePaymentIntent(ctx, userID.String(), 6000, "NGN", "")
		if err != nil {
			t.Fatalf("create intent: %v", err)
		}
		if _, err := payments.MarkPaymentIntentFailed(
			ctx,
			intent.ID,
			"failed-tx-"+uuid.New().String(),
			"failed",
			"declined",
		); err != nil {
			t.Fatalf("mark intent failed: %v", err)
		}
		if _, err := service.InitializePaymentCheckout(ctx, userID.String(), intent.ID.String()); !errors.Is(err, ErrPaymentIntentNotPayable) {
			t.Fatalf("failed intent checkout error = %v, want ErrPaymentIntentNotPayable", err)
		}
		if provider.callCount() != 0 {
			t.Fatalf("failed intent called provider %d times", provider.callCount())
		}
	})
}
