package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"uuid"

	"top1/internal/models"
	"top1/internal/repo"
	"top1/internal/services/flutterwave"

	"github.com/jackc/pgx/v5/pgxpool"
)

type fakePayoutProvider struct {
	enabled       bool
	mu            sync.Mutex
	initiateCalls int
	verifyCalls   int
	inputs        []flutterwave.InitiateTransferInput
	initiateFn    func(context.Context, flutterwave.InitiateTransferInput) (*flutterwave.TransferResult, error)
	verifyFn      func(context.Context, int64) (*flutterwave.TransferResult, error)
}

func (f *fakePayoutProvider) Enabled() bool {
	return f != nil && f.enabled
}

func (f *fakePayoutProvider) InitiateTransfer(
	ctx context.Context,
	input flutterwave.InitiateTransferInput,
) (*flutterwave.TransferResult, error) {
	f.mu.Lock()
	f.initiateCalls++
	f.inputs = append(f.inputs, input)
	fn := f.initiateFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, input)
	}
	return &flutterwave.TransferResult{
		ID:          flutterwaveTestTransactionID() + 1000,
		Reference:   input.Reference,
		Status:      "successful",
		Currency:    input.Currency,
		AmountMinor: input.AmountMinor,
	}, nil
}

func (f *fakePayoutProvider) VerifyTransfer(
	ctx context.Context,
	transferID int64,
) (*flutterwave.TransferResult, error) {
	f.mu.Lock()
	f.verifyCalls++
	fn := f.verifyFn
	f.mu.Unlock()
	if fn == nil {
		return nil, flutterwave.ErrNotFound
	}
	return fn(ctx, transferID)
}

func (f *fakePayoutProvider) counts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.initiateCalls, f.verifyCalls
}

func (f *fakePayoutProvider) recordedInputs() []flutterwave.InitiateTransferInput {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]flutterwave.InitiateTransferInput(nil), f.inputs...)
}

func newPayoutServiceForPool(
	t *testing.T,
	pool *pgxpool.Pool,
	ledgerRepo *repo.LedgerRepository,
	ledgerService *LedgerService,
	provider PayoutProvider,
	enabled bool,
	corridors []string,
	stablecoin bool,
) *PayoutService {
	t.Helper()
	return NewPayoutService(
		repo.NewPayoutRepository(pool),
		ledgerRepo,
		ledgerService,
		provider,
		testPaymentsEncryptionKeyHex(),
		enabled,
		corridors,
		stablecoin,
		"",
	)
}

func TestIntegrationPayoutCreateCompleteAndReplay(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	ledgerRepo := repo.NewLedgerRepository(pool)
	ledgerService := NewLedgerService(ledgerRepo)
	provider := &fakePayoutProvider{enabled: true}
	service := newPayoutServiceForPool(t, pool, ledgerRepo, ledgerService, provider, true, []string{"NGN_BANK", "USD_BANK"}, false)
	payoutRepo := repo.NewPayoutRepository(pool)
	userID := createLedgerTestUser(t, pool)
	creditAvailableWallet(t, ctx, ledgerRepo, ledgerService, userID, models.CurrencyNGN, 100000)
	clearingAccount, err := ledgerService.EnsureAccount(
		ctx,
		repo.ProviderClearingAccountKey(models.PaymentProviderFlutterwave, models.CurrencyNGN),
		models.LedgerAccountTypeProviderClearing,
		models.CurrencyNGN,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("ensure clearing before payout: %v", err)
	}
	clearingStart := accountBalance(t, pool, clearingAccount.ID)
	pendingAccount, err := ledgerService.EnsureAccount(
		ctx,
		repo.PayoutPendingAccountKey(models.PaymentProviderFlutterwave, models.CurrencyNGN),
		models.LedgerAccountTypePayoutPending,
		models.CurrencyNGN,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("ensure payout pending before payout: %v", err)
	}
	pendingStart := accountBalance(t, pool, pendingAccount.ID)
	feeAccount, err := ledgerService.EnsureAccount(
		ctx,
		repo.ProviderFeeExpenseAccountKey(models.PaymentProviderFlutterwave, models.CurrencyNGN),
		models.LedgerAccountTypeProviderFeeExpense,
		models.CurrencyNGN,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("ensure fee account before payout: %v", err)
	}
	feeStart := accountBalance(t, pool, feeAccount.ID)

	transferID := flutterwaveTestTransactionID()
	const amount int64 = 50000
	const feeMinor int64 = 100
	provider.initiateFn = func(ctx context.Context, input flutterwave.InitiateTransferInput) (*flutterwave.TransferResult, error) {
		return &flutterwave.TransferResult{
			ID:          transferID,
			Reference:   input.Reference,
			Status:      "successful",
			Currency:    input.Currency,
			AmountMinor: input.AmountMinor,
			FeeMinor:    feeMinor,
		}, nil
	}

	const accountNumber = "0123456789"
	key := "payout-" + uuid.New().String()
	payout, created, err := service.CreatePayout(
		ctx,
		userID.String(),
		amount,
		"NGN",
		"NGN_BANK",
		"044",
		accountNumber,
		"Ada Lovelace",
		key,
	)
	if err != nil {
		t.Fatalf("CreatePayout: %v", err)
	}
	if !created ||
		payout.Status != models.PayoutStatusPaid ||
		payout.AmountMinor != amount ||
		payout.FeeMinor != feeMinor ||
		payout.Currency != models.CurrencyNGN ||
		payout.Corridor != "NGN_BANK" ||
		payout.AccountBank != "044" ||
		payout.AccountNumberMasked != "****6789" ||
		payout.AccountName == nil || *payout.AccountName != "Ada Lovelace" ||
		payout.ProviderTransferID == nil || *payout.ProviderTransferID != fmt.Sprintf("%d", transferID) ||
		payout.ReserveLedgerTxID == nil ||
		payout.CompletionLedgerTxID == nil ||
		payout.ReleaseLedgerTxID != nil ||
		payout.CompletedAt == nil {
		t.Fatalf("completed payout = %+v, created %v", payout, created)
	}

	initiateCalls, verifyCalls := provider.counts()
	if initiateCalls != 1 || verifyCalls != 0 {
		t.Fatalf("provider calls = initiate %d verify %d, want 1/0", initiateCalls, verifyCalls)
	}
	inputs := provider.recordedInputs()
	input := inputs[0]
	if input.Reference != payout.ProviderReference ||
		input.AmountMinor != amount ||
		input.Currency != models.CurrencyNGN ||
		input.AccountBank != "044" ||
		input.AccountNumber != accountNumber ||
		input.AccountName != "Ada Lovelace" ||
		input.Narration != "Top1 payout "+payout.ProviderReference {
		t.Fatalf("provider input = %+v", input)
	}

	assertWalletBalance(t, ctx, ledgerService, userID, models.CurrencyNGN, 0, 50000)
	if got := countLedgerTransactionsForKey(t, pool, "payout:reserve:"+payout.ID.String()); got != 1 {
		t.Fatalf("reserve ledger transactions = %d, want 1", got)
	}
	if got := countLedgerTransactionsForKey(t, pool, "payout:complete:"+payout.ID.String()); got != 1 {
		t.Fatalf("completion ledger transactions = %d, want 1", got)
	}
	if got := accountBalance(t, pool, pendingAccount.ID); got != pendingStart {
		t.Fatalf("payout pending balance = %d, want %d", got, pendingStart)
	}
	if got := accountBalance(t, pool, feeAccount.ID); got != feeStart+feeMinor {
		t.Fatalf("provider fee expense balance = %d, want %d", got, feeStart+feeMinor)
	}
	// Completion credits the clearing asset for payout amount + provider fee.
	if got := accountBalance(t, pool, clearingAccount.ID); got != clearingStart-amount-feeMinor {
		t.Fatalf("clearing balance = %d, want %d", got, clearingStart-amount-feeMinor)
	}

	// Account number is encrypted at rest and never serialized.
	stored, err := payoutRepo.GetPayoutByID(ctx, payout.ID)
	if err != nil {
		t.Fatalf("reload payout: %v", err)
	}
	keyBytes, _ := parsePaymentsEncryptionKey(testPaymentsEncryptionKeyHex())
	decrypted, err := decryptPaymentIdentity(stored.AccountNumberEncrypted, keyBytes)
	if err != nil || decrypted != accountNumber {
		t.Fatalf("decrypt stored payout account = %q, %v", decrypted, err)
	}
	if bytes.Contains(stored.AccountNumberEncrypted, []byte(accountNumber)) {
		t.Fatal("stored payout ciphertext contains plaintext account number")
	}
	encoded, err := json.Marshal(payout)
	if err != nil {
		t.Fatalf("marshal payout: %v", err)
	}
	for _, forbidden := range []string{accountNumber, "account_number_encrypted", "client_idempotency_key"} {
		if bytes.Contains(encoded, []byte(forbidden)) {
			t.Fatalf("payout JSON leaked %q: %s", forbidden, encoded)
		}
	}

	// Same idempotency key/parameters replays the payout without another
	// provider call or ledger posting.
	replayed, created, err := service.CreatePayout(
		ctx,
		userID.String(),
		amount,
		"ngn",
		"NGN_BANK",
		"044",
		accountNumber,
		"Ada Lovelace",
		key,
	)
	if err != nil {
		t.Fatalf("replay CreatePayout: %v", err)
	}
	if created || replayed.ID != payout.ID || replayed.Status != models.PayoutStatusPaid {
		t.Fatalf("replayed payout = %+v, created %v", replayed, created)
	}
	if initCalls, _ := provider.counts(); initCalls != 1 {
		t.Fatalf("provider calls after replay = %d, want 1", initCalls)
	}
	if _, _, err := service.CreatePayout(
		ctx,
		userID.String(),
		amount+1,
		"NGN",
		"NGN_BANK",
		"044",
		accountNumber,
		"Ada Lovelace",
		key,
	); !errors.Is(err, ErrPayoutIdempotencyConflict) {
		t.Fatalf("payout idempotency conflict error = %v, want ErrPayoutIdempotencyConflict", err)
	}
	if _, _, err := service.CreatePayout(
		ctx,
		userID.String(),
		amount,
		"NGN",
		"NGN_BANK",
		"044",
		"9876543210",
		"Ada Lovelace",
		key,
	); !errors.Is(err, ErrPayoutIdempotencyConflict) {
		t.Fatalf("payout account conflict error = %v, want ErrPayoutIdempotencyConflict", err)
	}
	assertWalletBalance(t, ctx, ledgerService, userID, models.CurrencyNGN, 0, 50000)
}

func TestIntegrationPayoutProcessingRefreshAndFailureRelease(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	ledgerRepo := repo.NewLedgerRepository(pool)
	ledgerService := NewLedgerService(ledgerRepo)
	provider := &fakePayoutProvider{enabled: true}
	service := newPayoutServiceForPool(t, pool, ledgerRepo, ledgerService, provider, true, []string{"NGN_BANK", "USD_BANK"}, false)
	userID := createLedgerTestUser(t, pool)
	creditAvailableWallet(t, ctx, ledgerRepo, ledgerService, userID, models.CurrencyNGN, 80000)

	t.Run("processing payout refreshes to paid", func(t *testing.T) {
		transferID := flutterwaveTestTransactionID()
		provider.initiateFn = func(ctx context.Context, input flutterwave.InitiateTransferInput) (*flutterwave.TransferResult, error) {
			return &flutterwave.TransferResult{
				ID:          transferID,
				Reference:   input.Reference,
				Status:      "pending",
				Currency:    input.Currency,
				AmountMinor: input.AmountMinor,
			}, nil
		}
		const amount int64 = 30000
		payout, created, err := service.CreatePayout(
			ctx,
			userID.String(),
			amount,
			"NGN",
			"NGN_BANK",
			"044",
			"1111222233",
			"Grace Hopper",
			"processing-"+uuid.New().String(),
		)
		if err != nil || !created {
			t.Fatalf("CreatePayout processing = %+v, created %v, err %v", payout, created, err)
		}
		if payout.Status != models.PayoutStatusProcessing ||
			payout.ProviderTransferID == nil ||
			*payout.ProviderTransferID != fmt.Sprintf("%d", transferID) ||
			payout.ReserveLedgerTxID == nil ||
			payout.CompletionLedgerTxID != nil {
			t.Fatalf("processing payout = %+v", payout)
		}
		assertWalletBalance(t, ctx, ledgerService, userID, models.CurrencyNGN, 0, 50000)

		const feeMinor int64 = 25
		provider.verifyFn = func(ctx context.Context, id int64) (*flutterwave.TransferResult, error) {
			if id != transferID {
				return nil, flutterwave.ErrNotFound
			}
			return &flutterwave.TransferResult{
				ID:          transferID,
				Reference:   payout.ProviderReference,
				Status:      "successful",
				Currency:    models.CurrencyNGN,
				AmountMinor: amount,
				FeeMinor:    feeMinor,
			}, nil
		}
		refreshed, err := service.RefreshPayout(ctx, userID.String(), payout.ID.String())
		if err != nil {
			t.Fatalf("RefreshPayout paid: %v", err)
		}
		if refreshed.Status != models.PayoutStatusPaid ||
			refreshed.FeeMinor != feeMinor ||
			refreshed.CompletionLedgerTxID == nil ||
			refreshed.ReleaseLedgerTxID != nil {
			t.Fatalf("refreshed paid payout = %+v", refreshed)
		}
		assertWalletBalance(t, ctx, ledgerService, userID, models.CurrencyNGN, 0, 50000)
		_, verifyBefore := provider.counts()
		again, err := service.RefreshPayout(ctx, userID.String(), payout.ID.String())
		if err != nil {
			t.Fatalf("repeat RefreshPayout paid: %v", err)
		}
		if again.Status != models.PayoutStatusPaid {
			t.Fatalf("repeat paid payout = %+v", again)
		}
		_, verifyAfter := provider.counts()
		if verifyAfter != verifyBefore {
			t.Fatalf("paid payout refresh called verify again: %d -> %d", verifyBefore, verifyAfter)
		}
	})

	t.Run("provider initiation failure releases reservation", func(t *testing.T) {
		const accountNumber = "2222333344"
		provider.initiateFn = func(ctx context.Context, input flutterwave.InitiateTransferInput) (*flutterwave.TransferResult, error) {
			return nil, &flutterwave.APIError{
				StatusCode: 400,
				Message:    "provider rejected account " + accountNumber,
			}
		}
		key := "fail-init-" + uuid.New().String()
		_, _, err := service.CreatePayout(
			ctx,
			userID.String(),
			10000,
			"NGN",
			"NGN_BANK",
			"044",
			accountNumber,
			"Linus Torvalds",
			key,
		)
		if !errors.Is(err, ErrPayoutProviderFailed) {
			t.Fatalf("provider failure error = %v, want ErrPayoutProviderFailed", err)
		}
		if strings.Contains(err.Error(), accountNumber) {
			t.Fatalf("error leaked account number: %v", err)
		}
		payout, err := repo.NewPayoutRepository(pool).GetPayoutByUserAndIdempotencyKey(ctx, userID, key)
		if err != nil {
			t.Fatalf("load failed payout: %v", err)
		}
		if payout.Status != models.PayoutStatusFailed ||
			payout.ReleaseLedgerTxID == nil ||
			payout.FailureReason == nil ||
			strings.Contains(*payout.FailureReason, accountNumber) ||
			!strings.Contains(*payout.FailureReason, "[redacted]") {
			t.Fatalf("failed payout = %+v", payout)
		}
		if got := countLedgerTransactionsForKey(t, pool, "payout:release:"+payout.ID.String()); got != 1 {
			t.Fatalf("release ledger transactions = %d, want 1", got)
		}
		// Replaying the failed payout does not call provider or move funds.
		beforeCalls, _ := provider.counts()
		replayed, created, err := service.CreatePayout(
			ctx,
			userID.String(),
			10000,
			"NGN",
			"NGN_BANK",
			"044",
			accountNumber,
			"Linus Torvalds",
			key,
		)
		if err != nil || created || replayed.ID != payout.ID || replayed.Status != models.PayoutStatusFailed {
			t.Fatalf("replayed failed payout = %+v, created %v, err %v", replayed, created, err)
		}
		afterCalls, _ := provider.counts()
		if afterCalls != beforeCalls {
			t.Fatalf("replaying failed payout called provider: %d -> %d", beforeCalls, afterCalls)
		}
	})

	t.Run("provider verify failure releases processing reservation", func(t *testing.T) {
		transferID := flutterwaveTestTransactionID()
		provider.initiateFn = func(ctx context.Context, input flutterwave.InitiateTransferInput) (*flutterwave.TransferResult, error) {
			return &flutterwave.TransferResult{
				ID:          transferID,
				Reference:   input.Reference,
				Status:      "processing",
				Currency:    input.Currency,
				AmountMinor: input.AmountMinor,
			}, nil
		}
		const amount int64 = 7000
		availableBefore := int64(50000)
		payout, _, err := service.CreatePayout(
			ctx,
			userID.String(),
			amount,
			"NGN",
			"NGN_BANK",
			"044",
			"3333444455",
			"Margaret Hamilton",
			"verify-fail-"+uuid.New().String(),
		)
		if err != nil || payout.Status != models.PayoutStatusProcessing {
			t.Fatalf("processing payout = %+v, err %v", payout, err)
		}
		assertWalletBalance(t, ctx, ledgerService, userID, models.CurrencyNGN, 0, availableBefore-amount)

		provider.verifyFn = func(ctx context.Context, id int64) (*flutterwave.TransferResult, error) {
			return &flutterwave.TransferResult{
				ID:          transferID,
				Reference:   payout.ProviderReference,
				Status:      "failed",
				Currency:    models.CurrencyNGN,
				AmountMinor: amount,
			}, nil
		}
		refreshed, err := service.RefreshPayout(ctx, userID.String(), payout.ID.String())
		if err != nil {
			t.Fatalf("RefreshPayout failed: %v", err)
		}
		if refreshed.Status != models.PayoutStatusFailed ||
			refreshed.ReleaseLedgerTxID == nil ||
			refreshed.CompletionLedgerTxID != nil ||
			refreshed.ProviderStatus == nil || *refreshed.ProviderStatus != "failed" {
			t.Fatalf("failed refreshed payout = %+v", refreshed)
		}
		assertWalletBalance(t, ctx, ledgerService, userID, models.CurrencyNGN, 0, availableBefore)
		if got := countLedgerTransactionsForKey(t, pool, "payout:release:"+payout.ID.String()); got != 1 {
			t.Fatalf("release ledger transactions = %d, want 1", got)
		}
	})

	t.Run("invalid provider reply releases reservation", func(t *testing.T) {
		provider.initiateFn = func(ctx context.Context, input flutterwave.InitiateTransferInput) (*flutterwave.TransferResult, error) {
			return &flutterwave.TransferResult{
				ID:          flutterwaveTestTransactionID(),
				Reference:   "different-reference",
				Status:      "successful",
				Currency:    input.Currency,
				AmountMinor: input.AmountMinor,
			}, nil
		}
		availableBefore := int64(50000)
		key := "invalid-reply-" + uuid.New().String()
		_, _, err := service.CreatePayout(
			ctx,
			userID.String(),
			6000,
			"NGN",
			"NGN_BANK",
			"044",
			"4444555566",
			"Alan Turing",
			key,
		)
		if !errors.Is(err, ErrPayoutInvalidProviderReply) {
			t.Fatalf("invalid reply error = %v, want ErrPayoutInvalidProviderReply", err)
		}
		payout, err := repo.NewPayoutRepository(pool).GetPayoutByUserAndIdempotencyKey(ctx, userID, key)
		if err != nil {
			t.Fatalf("load invalid payout: %v", err)
		}
		if payout.Status != models.PayoutStatusProcessing ||
			payout.ReleaseLedgerTxID != nil ||
			payout.ReserveLedgerTxID == nil ||
			payout.FailureReason == nil {
			t.Fatalf("invalid reply payout should stay reserved for review: %+v", payout)
		}
		assertWalletBalance(t, ctx, ledgerService, userID, models.CurrencyNGN, 0, availableBefore-6000)
		if got := countLedgerTransactionsForKey(t, pool, "payout:release:"+payout.ID.String()); got != 0 {
			t.Fatalf("invalid reply released reservation unexpectedly: %d", got)
		}
	})

	t.Run("ambiguous provider error keeps reservation for review", func(t *testing.T) {
		provider.initiateFn = func(ctx context.Context, input flutterwave.InitiateTransferInput) (*flutterwave.TransferResult, error) {
			return nil, flutterwave.ErrProviderUnavailable
		}
		key := "ambiguous-init-" + uuid.New().String()
		_, _, err := service.CreatePayout(
			ctx,
			userID.String(),
			4000,
			"NGN",
			"NGN_BANK",
			"044",
			"5555666677",
			"Grace Hopper",
			key,
		)
		if !errors.Is(err, ErrPayoutProviderFailed) {
			t.Fatalf("ambiguous error = %v, want ErrPayoutProviderFailed", err)
		}
		payout, err := repo.NewPayoutRepository(pool).GetPayoutByUserAndIdempotencyKey(ctx, userID, key)
		if err != nil {
			t.Fatalf("load ambiguous payout: %v", err)
		}
		if payout.Status != models.PayoutStatusProcessing ||
			payout.ReserveLedgerTxID == nil ||
			payout.ReleaseLedgerTxID != nil ||
			payout.ProviderTransferID != nil ||
			payout.FailureReason == nil ||
			!strings.Contains(*payout.FailureReason, "ambiguous") {
			t.Fatalf("ambiguous payout = %+v", payout)
		}
		if got := countLedgerTransactionsForKey(t, pool, "payout:release:"+payout.ID.String()); got != 0 {
			t.Fatalf("ambiguous payout released reservation unexpectedly: %d", got)
		}
	})
}

func TestIntegrationPayoutValidationFlagsAndInsufficientFunds(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	ledgerRepo := repo.NewLedgerRepository(pool)
	ledgerService := NewLedgerService(ledgerRepo)
	provider := &fakePayoutProvider{enabled: true}
	userID := createLedgerTestUser(t, pool)
	payoutRepo := repo.NewPayoutRepository(pool)

	disabledService := newPayoutServiceForPool(t, pool, ledgerRepo, ledgerService, provider, false, []string{"NGN_BANK"}, false)
	if _, _, err := disabledService.CreatePayout(ctx, userID.String(), 1000, "NGN", "NGN_BANK", "044", "0123456789", "", ""); !errors.Is(err, ErrPayoutsDisabled) {
		t.Fatalf("disabled error = %v, want ErrPayoutsDisabled", err)
	}
	if calls, _ := provider.counts(); calls != 0 {
		t.Fatalf("disabled payouts called provider %d times", calls)
	}

	service := newPayoutServiceForPool(t, pool, ledgerRepo, ledgerService, provider, true, []string{"NGN_BANK", "USD_BANK", "NGN_STABLECOIN", "USD_STABLECOIN"}, false)
	validationCases := []struct {
		name string
		args func() (string, int64, string, string, string, string, string, string)
		want error
	}{
		{"bad user", func() (string, int64, string, string, string, string, string, string) {
			return "bad", 1000, "NGN", "NGN_BANK", "044", "0123456789", "", ""
		}, ErrPayoutInvalidUserID},
		{"bad amount", func() (string, int64, string, string, string, string, string, string) {
			return userID.String(), 1, "NGN", "NGN_BANK", "044", "0123456789", "", ""
		}, ErrPayoutInvalidAmount},
		{"bad currency", func() (string, int64, string, string, string, string, string, string) {
			return userID.String(), 1000, "GBP", "NGN_BANK", "044", "0123456789", "", ""
		}, ErrPayoutInvalidCurrency},
		{"corridor not configured", func() (string, int64, string, string, string, string, string, string) {
			return userID.String(), 1000, "NGN", "EUR_BANK", "044", "0123456789", "", ""
		}, ErrPayoutCorridorNotAllowed},
		{"corridor currency mismatch", func() (string, int64, string, string, string, string, string, string) {
			return userID.String(), 1000, "USD", "NGN_BANK", "044", "0123456789", "", ""
		}, ErrPayoutInvalidCurrency},
		{"stablecoin disabled", func() (string, int64, string, string, string, string, string, string) {
			return userID.String(), 1000, "NGN", "NGN_STABLECOIN", "POLYGON", "0x742d35Cc6634C0532925a3b844Bc454e4438f44e", "", ""
		}, ErrPayoutStablecoinDisabled},
		{"missing bank", func() (string, int64, string, string, string, string, string, string) {
			return userID.String(), 1000, "NGN", "NGN_BANK", "", "0123456789", "", ""
		}, ErrPayoutInvalidBankCode},
		{"bad account", func() (string, int64, string, string, string, string, string, string) {
			return userID.String(), 1000, "NGN", "NGN_BANK", "044", "12ab", "", ""
		}, ErrPayoutInvalidAccountNumber},
		{"long account name", func() (string, int64, string, string, string, string, string, string) {
			return userID.String(), 1000, "NGN", "NGN_BANK", "044", "0123456789", strings.Repeat("a", 129), ""
		}, ErrPayoutInvalidAccountName},
		{"bad idempotency", func() (string, int64, string, string, string, string, string, string) {
			return userID.String(), 1000, "NGN", "NGN_BANK", "044", "0123456789", "", "bad key"
		}, ErrPayoutInvalidIdempotency},
	}
	for _, tc := range validationCases {
		t.Run(tc.name, func(t *testing.T) {
			u, amount, currency, corridor, bank, account, name, key := tc.args()
			if _, _, err := service.CreatePayout(ctx, u, amount, currency, corridor, bank, account, name, key); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
	if calls, _ := provider.counts(); calls != 0 {
		t.Fatalf("invalid payout requests called provider %d times", calls)
	}

	// Missing provider or encryption key is a not-configured error.
	notConfiguredService := NewPayoutService(
		payoutRepo,
		ledgerRepo,
		ledgerService,
		&fakePayoutProvider{enabled: false},
		"",
		true,
		[]string{"NGN_BANK"},
		false,
		"",
	)
	if _, _, err := notConfiguredService.CreatePayout(ctx, userID.String(), 1000, "NGN", "NGN_BANK", "044", "0123456789", "", ""); !errors.Is(err, ErrPayoutsNotConfigured) {
		t.Fatalf("not configured error = %v, want ErrPayoutsNotConfigured", err)
	}

	// Insufficient available balance fails the payout row before reserving
	// ledger funds and without calling provider.
	creditAvailableWallet(t, ctx, ledgerRepo, ledgerService, userID, models.CurrencyNGN, 500)
	key := "insufficient-" + uuid.New().String()
	if _, _, err := service.CreatePayout(ctx, userID.String(), 5000, "NGN", "NGN_BANK", "044", "0123456789", "", key); !errors.Is(err, ErrPayoutInsufficientFunds) {
		t.Fatalf("insufficient error = %v, want ErrPayoutInsufficientFunds", err)
	}
	if calls, _ := provider.counts(); calls != 0 {
		t.Fatalf("insufficient payout called provider %d times", calls)
	}
	payout, err := payoutRepo.GetPayoutByUserAndIdempotencyKey(ctx, userID, key)
	if err != nil {
		t.Fatalf("load insufficient payout: %v", err)
	}
	if payout.Status != models.PayoutStatusFailed ||
		payout.ReserveLedgerTxID != nil ||
		payout.ReleaseLedgerTxID != nil ||
		payout.FailureReason == nil {
		t.Fatalf("insufficient payout = %+v", payout)
	}
	assertWalletBalance(t, ctx, ledgerService, userID, models.CurrencyNGN, 0, 500)

	// Ownership and admin list/filter checks.
	otherUserID := createLedgerTestUser(t, pool)
	if _, err := service.GetPayout(ctx, otherUserID.String(), payout.ID.String()); !errors.Is(err, ErrPayoutNotFound) {
		t.Fatalf("other user get payout error = %v, want ErrPayoutNotFound", err)
	}
	if _, err := service.RefreshPayout(ctx, otherUserID.String(), payout.ID.String()); !errors.Is(err, ErrPayoutNotFound) {
		t.Fatalf("other user refresh payout error = %v, want ErrPayoutNotFound", err)
	}
	adminList, err := service.AdminListPayouts(ctx, "failed", 20, 0)
	if err != nil || len(adminList.Payouts) == 0 {
		t.Fatalf("AdminListPayouts = %+v, %v", adminList, err)
	}
	if _, err := service.AdminListPayouts(ctx, "bogus", 20, 0); !errors.Is(err, ErrPayoutStateConflict) {
		t.Fatalf("bad admin status error = %v, want ErrPayoutStateConflict", err)
	}
	if _, err := service.AdminRefreshPayout(ctx, payout.ID.String()); err != nil {
		t.Fatalf("AdminRefreshPayout failed payout: %v", err)
	}
}

func TestIntegrationPayoutUSDCorridorsMetaEncryptionAndReferenceSuffix(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	ledgerRepo := repo.NewLedgerRepository(pool)
	ledgerService := NewLedgerService(ledgerRepo)
	provider := &fakePayoutProvider{enabled: true}
	service := NewPayoutService(
		repo.NewPayoutRepository(pool),
		ledgerRepo,
		ledgerService,
		provider,
		testPaymentsEncryptionKeyHex(),
		true,
		[]string{"NGN_BANK", "USD_BANK"},
		false,
		"_PMCKDU_1",
	)
	userID := createLedgerTestUserWithNationality(t, pool, "US")
	creditAvailableWallet(t, ctx, ledgerRepo, ledgerService, userID, models.CurrencyUSD, 100000)

	t.Run("international USD payout uses meta and encrypts details", func(t *testing.T) {
		const accountNumber = "US12345678"
		transferID := flutterwaveTestTransactionID()
		provider.initiateFn = func(ctx context.Context, input flutterwave.InitiateTransferInput) (*flutterwave.TransferResult, error) {
			if input.Reference != "top1-payout-"+input.Reference {
				// reference is checked below against the persisted payout
			}
			return &flutterwave.TransferResult{
				ID:          transferID,
				Reference:   input.Reference,
				Status:      "successful",
				Currency:    input.Currency,
				AmountMinor: input.AmountMinor,
				FeeMinor:    25,
			}, nil
		}
		meta := map[string]string{
			"routing_number":      "101019644",
			"swift_code":          "IRVTUS3N",
			"bank_name":           "BANK OF AMERICA, N.A.",
			"account_type":        "CHECKING",
			"beneficiary_address": "San Francisco, 4 Newton",
			"postal_code":         "EC2A",
			"street_number":       "31",
			"street_name":         "Handelsbank Elsenheimer Str.",
		}
		key := "usd-intl-" + uuid.New().String()
		payout, created, err := service.CreatePayoutWithMeta(
			ctx,
			userID.String(),
			1500,
			"USD",
			"USD_BANK",
			"",
			accountNumber,
			"Mark Cuban",
			meta,
			key,
		)
		if err != nil {
			t.Fatalf("CreatePayoutWithMeta international USD: %v", err)
		}
		if !created ||
			payout.Status != models.PayoutStatusPaid ||
			payout.Currency != models.CurrencyUSD ||
			payout.AmountMinor != 1500 ||
			payout.AccountBank != "" ||
			payout.AccountNumberMasked != "****5678" ||
			payout.FeeMinor != 25 ||
			!strings.HasSuffix(payout.ProviderReference, "_PMCKDU_1") ||
			payout.ProviderTransferID == nil ||
			*payout.ProviderTransferID != fmt.Sprintf("%d", transferID) {
			t.Fatalf("international USD payout = %+v, created %v", payout, created)
		}
		inputs := provider.recordedInputs()
		input := inputs[len(inputs)-1]
		if input.Currency != models.CurrencyUSD ||
			input.AccountBank != "" ||
			input.AccountNumber != accountNumber ||
			input.AccountName != "Mark Cuban" ||
			input.Meta["routing_number"] != "101019644" ||
			input.Meta["swift_code"] != "IRVTUS3N" ||
			input.Meta["account_type"] != "checking" {
			t.Fatalf("provider input = %+v", input)
		}
		if input.Reference != payout.ProviderReference || !strings.HasSuffix(input.Reference, "_PMCKDU_1") {
			t.Fatalf("provider reference = %q, payout = %q", input.Reference, payout.ProviderReference)
		}

		stored, err := repo.NewPayoutRepository(pool).GetPayoutByID(ctx, payout.ID)
		if err != nil {
			t.Fatalf("reload payout: %v", err)
		}
		if len(stored.PayoutDetailsEncrypted) == 0 ||
			bytes.Contains(stored.PayoutDetailsEncrypted, []byte("routing_number")) ||
			bytes.Contains(stored.PayoutDetailsEncrypted, []byte("101019644")) {
			t.Fatal("payout details were not encrypted at rest")
		}
		keyBytes, _ := parsePaymentsEncryptionKey(testPaymentsEncryptionKeyHex())
		decrypted, err := decryptPayoutDetailsMap(stored.PayoutDetailsEncrypted, keyBytes)
		if err != nil || decrypted["routing_number"] != "101019644" || decrypted["account_type"] != "checking" {
			t.Fatalf("decrypted payout details = %#v, err %v", decrypted, err)
		}
		encoded, _ := json.Marshal(payout)
		if bytes.Contains(encoded, []byte("payout_details_encrypted")) ||
			bytes.Contains(encoded, []byte("101019644")) {
			t.Fatalf("payout JSON leaked details: %s", encoded)
		}

		// Same key/params/meta replays; changed meta conflicts.
		replayed, created, err := service.CreatePayoutWithMeta(
			ctx, userID.String(), 1500, "USD", "USD_BANK", "", accountNumber, "Mark Cuban", meta, key,
		)
		if err != nil || created || replayed.ID != payout.ID {
			t.Fatalf("replayed USD payout = %+v, created %v, err %v", replayed, created, err)
		}
		changedMeta := make(map[string]string, len(meta))
		for k, v := range meta {
			changedMeta[k] = v
		}
		changedMeta["street_number"] = "32"
		if _, _, err := service.CreatePayoutWithMeta(
			ctx, userID.String(), 1500, "USD", "USD_BANK", "", accountNumber, "Mark Cuban", changedMeta, key,
		); !errors.Is(err, ErrPayoutIdempotencyConflict) {
			t.Fatalf("changed meta error = %v, want ErrPayoutIdempotencyConflict", err)
		}
	})

	t.Run("USD domiciliary uses account_bank", func(t *testing.T) {
		provider.initiateFn = func(ctx context.Context, input flutterwave.InitiateTransferInput) (*flutterwave.TransferResult, error) {
			return &flutterwave.TransferResult{
				ID:          flutterwaveTestTransactionID(),
				Reference:   input.Reference,
				Status:      "successful",
				Currency:    input.Currency,
				AmountMinor: input.AmountMinor,
			}, nil
		}
		payout, _, err := service.CreatePayoutWithMeta(
			ctx,
			userID.String(),
			2000,
			"USD",
			"USD_BANK",
			"044",
			"0690000031",
			"Domiciliary User",
			map[string]string{
				"sender":              "Top1",
				"beneficiary_country": "NG",
			},
			"usd-dom-"+uuid.New().String(),
		)
		if err != nil {
			t.Fatalf("CreatePayoutWithMeta USD domiciliary: %v", err)
		}
		if payout.Status != models.PayoutStatusPaid || payout.AccountBank != "044" ||
			payout.AccountNumberMasked != "****0031" {
			t.Fatalf("USD domiciliary payout = %+v", payout)
		}
		inputs := provider.recordedInputs()
		input := inputs[len(inputs)-1]
		if input.AccountBank != "044" ||
			input.AccountNumber != "0690000031" ||
			input.Meta["sender"] != "Top1" {
			t.Fatalf("USD domiciliary provider input = %+v", input)
		}
	})

	t.Run("international USD validation errors", func(t *testing.T) {
		validMeta := map[string]string{
			"routing_number":      "101019644",
			"swift_code":          "IRVTUS3N",
			"bank_name":           "BANK OF AMERICA",
			"account_type":        "checking",
			"beneficiary_address": "San Francisco",
			"postal_code":         "94105",
			"street_number":       "31",
			"street_name":         "Main St",
		}
		if _, _, err := service.CreatePayoutWithMeta(ctx, userID.String(), 1000, "USD", "USD_BANK", "", "US12345678", "", validMeta, ""); !errors.Is(err, ErrPayoutInvalidAccountName) {
			t.Fatalf("missing beneficiary name error = %v, want ErrPayoutInvalidAccountName", err)
		}
		if _, _, err := service.CreatePayoutWithMeta(ctx, userID.String(), 1000, "USD", "USD_BANK", "", "US12345678", "Mark Cuban", nil, ""); !errors.Is(err, ErrPayoutInvalidMeta) {
			t.Fatalf("missing meta error = %v, want ErrPayoutInvalidMeta", err)
		}
		badMeta := make(map[string]string, len(validMeta))
		for k, v := range validMeta {
			badMeta[k] = v
		}
		badMeta["account_type"] = "savings"
		if _, _, err := service.CreatePayoutWithMeta(ctx, userID.String(), 1000, "USD", "USD_BANK", "", "US12345678", "Mark Cuban", badMeta, ""); !errors.Is(err, ErrPayoutInvalidMeta) {
			t.Fatalf("bad account type error = %v, want ErrPayoutInvalidMeta", err)
		}
		if _, _, err := service.CreatePayoutWithMeta(ctx, userID.String(), 1000, "USD", "USD_BANK", "", "US12345678", "Mark Cuban", map[string]string{"routing_number": "123"}, ""); !errors.Is(err, ErrPayoutInvalidMeta) {
			t.Fatalf("incomplete meta error = %v, want ErrPayoutInvalidMeta", err)
		}
	})
}
