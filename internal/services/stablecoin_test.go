package services

import (
	"context"
	"errors"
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

type fakeStablecoinProvider struct {
	enabled       bool
	capabilities  *flutterwave.StablecoinCapabilities
	statement     []flutterwave.WalletStatementTransaction
	statementErr  error
	initiateCalls int
	verifyCalls   int
	mu            sync.Mutex
	initiateFn    func(context.Context, flutterwave.InitiateTransferInput) (*flutterwave.TransferResult, error)
	verifyFn      func(context.Context, int64) (*flutterwave.TransferResult, error)
	feeFn         func(context.Context, int64, string, string, string) (*flutterwave.TransferFeeResult, error)
	rateFn        func(context.Context, int64, string, string) (*flutterwave.TransferRateResult, error)
	inputs        []flutterwave.InitiateTransferInput
}

func (f *fakeStablecoinProvider) Enabled() bool { return f != nil && f.enabled }

func (f *fakeStablecoinProvider) GetStablecoinCapabilities(ctx context.Context) (*flutterwave.StablecoinCapabilities, error) {
	if f.capabilities != nil {
		return f.capabilities, nil
	}
	return defaultStablecoinCapabilities(), nil
}

func (f *fakeStablecoinProvider) ListWalletStatement(
	ctx context.Context,
	query flutterwave.WalletStatementQuery,
) ([]flutterwave.WalletStatementTransaction, error) {
	if f.statementErr != nil {
		return nil, f.statementErr
	}
	return append([]flutterwave.WalletStatementTransaction(nil), f.statement...), nil
}

func (f *fakeStablecoinProvider) InitiateTransfer(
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
		ID:            flutterwaveTestTransactionID(),
		Reference:     input.Reference,
		Status:        "new",
		Currency:      input.Currency,
		DebitCurrency: input.DebitCurrency,
		AmountMinor:   input.AmountMinor,
	}, nil
}

func (f *fakeStablecoinProvider) VerifyTransfer(ctx context.Context, transferID int64) (*flutterwave.TransferResult, error) {
	f.mu.Lock()
	f.verifyCalls++
	fn := f.verifyFn
	f.mu.Unlock()
	if fn == nil {
		return nil, flutterwave.ErrNotFound
	}
	return fn(ctx, transferID)
}

func (f *fakeStablecoinProvider) GetTransferFee(
	ctx context.Context,
	amountMinor int64,
	currency string,
	debitCurrency string,
	transferType string,
) (*flutterwave.TransferFeeResult, error) {
	if f.feeFn != nil {
		return f.feeFn(ctx, amountMinor, currency, debitCurrency, transferType)
	}
	return &flutterwave.TransferFeeResult{FeeMinor: 0, Currency: currency}, nil
}

func (f *fakeStablecoinProvider) GetTransferRate(
	ctx context.Context,
	destinationAmountMinor int64,
	destinationCurrency string,
	sourceCurrency string,
) (*flutterwave.TransferRateResult, error) {
	if f.rateFn != nil {
		return f.rateFn(ctx, destinationAmountMinor, destinationCurrency, sourceCurrency)
	}
	return nil, errors.New("unexpected rate call")
}

func (f *fakeStablecoinProvider) recordedInputs() []flutterwave.InitiateTransferInput {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]flutterwave.InitiateTransferInput(nil), f.inputs...)
}

func (f *fakeStablecoinProvider) callCounts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.initiateCalls, f.verifyCalls
}

func defaultStablecoinCapabilities() *flutterwave.StablecoinCapabilities {
	return &flutterwave.StablecoinCapabilities{
		OutboundNetworksPerCurrency: map[string][]string{
			"POLYGON":  {"USDT", "USDC"},
			"SOLANA":   {"USDT", "USDC"},
			"ETHEREUM": {"USDT", "USDC"},
		},
		CryptoCurrencies: []string{"USDT", "USDC"},
		AllowedPairs: []flutterwave.StablecoinCurrencyPair{
			{DebitCurrency: "USDT", CreditCurrency: "NGN"},
			{DebitCurrency: "USDC", CreditCurrency: "NGN"},
			{DebitCurrency: "NGN", CreditCurrency: "USDT"},
			{DebitCurrency: "NGN", CreditCurrency: "USDC"},
			{DebitCurrency: "USDT", CreditCurrency: "USD"},
			{DebitCurrency: "USD", CreditCurrency: "USDT"},
		},
		InboundAddresses: []flutterwave.StablecoinInboundAddress{
			{Network: "polygon_mainnet", Currency: "USDC", Address: "0xUSDCINBOUND"},
			{Network: "polygon_mainnet", Currency: "USDT", Address: "0xUSDTINBOUND"},
			{Network: "eth_mainnet", Currency: "RLUSD", Address: "0xRLUSDINBOUND"},
		},
	}
}

func newStablecoinServiceForTest(
	pool *pgxpool.Pool,
	provider StablecoinProvider,
	ledgerRepo *repo.LedgerRepository,
	ledgerService *LedgerService,
	fundingEnabled bool,
) *StablecoinService {
	return NewStablecoinService(
		repo.NewStablecoinRepository(pool),
		repo.NewAuthRepository(pool),
		ledgerRepo,
		ledgerService,
		provider,
		"6940672",
		fundingEnabled,
		"",
	)
}

func TestIntegrationCryptoDepositVerificationAndConversion(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	ledgerRepo := repo.NewLedgerRepository(pool)
	ledgerService := NewLedgerService(ledgerRepo)
	txHash1 := "0x" + strings.ReplaceAll(uuid.New().String(), "-", "")
	txHash2 := "0x" + strings.ReplaceAll(uuid.New().String(), "-", "")
	provider := &fakeStablecoinProvider{
		enabled: true,
		statement: []flutterwave.WalletStatementTransaction{
			{Type: "C", Currency: "USDT", Reference: txHash1, AmountMinor: 100_000_000, TransactionType: "funding"},
			{Type: "C", Currency: "USDT", Reference: txHash2, AmountMinor: 50_000_000, TransactionType: "funding"},
		},
	}
	service := newStablecoinServiceForTest(pool, provider, ledgerRepo, ledgerService, true)
	service.now = func() time.Time { return time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC) }
	userID := createLedgerTestUser(t, pool)

	// 1 NGN costs 700 USDT minor (0.0007 USDT); conversion fee is 1.5 USDT.
	provider.feeFn = func(ctx context.Context, amountMinor int64, currency, debitCurrency, typ string) (*flutterwave.TransferFeeResult, error) {
		if currency != "NGN" || debitCurrency != "USDT" || typ != "wallet" {
			t.Fatalf("unexpected fee query amount=%d currency=%s debit=%s type=%s", amountMinor, currency, debitCurrency, typ)
		}
		return &flutterwave.TransferFeeResult{FeeMinor: 1_500_000, Currency: "USDT"}, nil
	}
	provider.rateFn = func(ctx context.Context, destMinor int64, destCurrency, sourceCurrency string) (*flutterwave.TransferRateResult, error) {
		if destCurrency != "NGN" || sourceCurrency != "USDT" || destMinor != 100 {
			t.Fatalf("unexpected rate query dest=%d %s source=%s", destMinor, destCurrency, sourceCurrency)
		}
		return &flutterwave.TransferRateResult{
			SourceCurrency:         "USDT",
			SourceAmountMinor:      700,
			DestinationCurrency:    "NGN",
			DestinationAmountMinor: 100,
			Rate:                   "1428.571428",
		}, nil
	}
	successfulConversion := func(transferID int64) func(context.Context, flutterwave.InitiateTransferInput) (*flutterwave.TransferResult, error) {
		return func(ctx context.Context, input flutterwave.InitiateTransferInput) (*flutterwave.TransferResult, error) {
			return &flutterwave.TransferResult{
				ID:            transferID,
				Reference:     input.Reference,
				Status:        "new",
				Currency:      input.Currency,
				DebitCurrency: input.DebitCurrency,
				AmountMinor:   input.AmountMinor,
				FeeMinor:      1_500_000,
				FeeCurrency:   "USDT",
			}, nil
		}
	}
	conversionTransferID1 := flutterwaveTestTransactionID()
	provider.initiateFn = successfulConversion(conversionTransferID1)

	config, err := service.GetDepositConfig(ctx, userID.String())
	if err != nil {
		t.Fatalf("GetDepositConfig: %v", err)
	}
	if !config.Enabled || len(config.DepositAddresses) != 2 {
		t.Fatalf("deposit config = %+v", config)
	}
	for _, address := range config.DepositAddresses {
		if address.Network != "POLYGON" || address.Coin == "RLUSD" {
			t.Fatalf("deposit address = %+v", address)
		}
	}

	if _, _, err := service.CreateCryptoDeposit(ctx, userID.String(), "RLUSD", "POLYGON", txHash1, 0); !errors.Is(err, ErrStablecoinInvalidCoin) {
		t.Fatalf("RLUSD error = %v, want ErrStablecoinInvalidCoin", err)
	}
	if _, _, err := service.CreateCryptoDeposit(ctx, userID.String(), "USDT", "POLYGON", "0xnotfound"+txHash1, 0); !errors.Is(err, ErrStablecoinDepositNotVerified) {
		t.Fatalf("unverified error = %v, want ErrStablecoinDepositNotVerified", err)
	}
	if _, _, err := service.CreateCryptoDeposit(ctx, userID.String(), "USDT", "POLYGON", txHash1, 99_000_000); !errors.Is(err, ErrStablecoinDepositAmountMismatch) {
		t.Fatalf("amount mismatch error = %v, want ErrStablecoinDepositAmountMismatch", err)
	}

	deposit, created, err := service.CreateCryptoDeposit(ctx, userID.String(), "usdt", "polygon", strings.ToUpper(txHash1), 100_000_000)
	if err != nil {
		t.Fatalf("CreateCryptoDeposit: %v", err)
	}
	if !created || deposit.Status != models.CryptoDepositStatusPending ||
		deposit.Coin != "USDT" || deposit.Network != "POLYGON" ||
		deposit.AmountMinor != 100_000_000 || deposit.ConversionID == nil ||
		deposit.Conversion == nil || deposit.Conversion.Status != models.WalletConversionStatusProcessing {
		t.Fatalf("created deposit = %+v conversion=%+v", deposit, deposit.Conversion)
	}
	// net source = 100 - 1.5 = 98.5 USDT; 98.5 * 1 NGN / 0.0007 = 140,714.28 NGN.
	const expectedNGNMinor int64 = 14_071_428
	if deposit.Conversion.SourceAmountMinor != 100_000_000 ||
		deposit.Conversion.DestinationAmountMinor != expectedNGNMinor ||
		deposit.Conversion.DestinationCurrency != "NGN" ||
		!strings.HasPrefix(deposit.Conversion.ProviderReference, "top1-convert-") {
		t.Fatalf("conversion = %+v", deposit.Conversion)
	}
	inputs := provider.recordedInputs()
	if len(inputs) != 1 {
		t.Fatalf("initiate calls = %d, want 1", len(inputs))
	}
	convInput := inputs[0]
	if convInput.AccountBank != "flutterwave" || convInput.AccountNumber != "6940672" ||
		convInput.DebitCurrency != "USDT" || convInput.Currency != "NGN" ||
		convInput.AmountMinor != expectedNGNMinor {
		t.Fatalf("conversion provider input = %+v", convInput)
	}
	assertWalletBalance(t, ctx, ledgerService, userID, models.CurrencyNGN, 0, 0)

	replayed, created, err := service.CreateCryptoDeposit(ctx, userID.String(), "USDT", "POLYGON", txHash1, 0)
	if err != nil || created || replayed.ID != deposit.ID {
		t.Fatalf("deposit replay = %+v created=%v err=%v", replayed, created, err)
	}
	if calls, _ := provider.callCounts(); calls != 1 {
		t.Fatalf("replay called provider %d times, want 1", calls)
	}

	otherUserID := createLedgerTestUser(t, pool)
	if _, _, err := service.CreateCryptoDeposit(ctx, otherUserID.String(), "USDT", "POLYGON", txHash1, 0); !errors.Is(err, ErrStablecoinDepositDuplicate) {
		t.Fatalf("other user deposit error = %v, want ErrStablecoinDepositDuplicate", err)
	}

	conversionID := deposit.Conversion.ID
	provider.verifyFn = func(ctx context.Context, id int64) (*flutterwave.TransferResult, error) {
		if id != conversionTransferID1 {
			return nil, flutterwave.ErrNotFound
		}
		return &flutterwave.TransferResult{
			ID:            conversionTransferID1,
			Reference:     deposit.Conversion.ProviderReference,
			Status:        "SUCCESSFUL",
			Currency:      "NGN",
			DebitCurrency: "USDT",
			AmountMinor:   expectedNGNMinor,
			FeeMinor:      1_500_000,
			FeeCurrency:   "USDT",
		}, nil
	}
	completed, err := service.RefreshConversion(ctx, userID.String(), conversionID.String())
	if err != nil {
		t.Fatalf("RefreshConversion: %v", err)
	}
	if completed.Status != models.WalletConversionStatusCompleted ||
		completed.LedgerTransactionID == nil || completed.CompletedAt == nil ||
		completed.FeeMinor != 1_500_000 || completed.FeeCurrency == nil || *completed.FeeCurrency != "USDT" {
		t.Fatalf("completed conversion = %+v", completed)
	}
	assertWalletBalance(t, ctx, ledgerService, userID, models.CurrencyNGN, 0, expectedNGNMinor)
	if got := countLedgerTransactionsForKey(t, pool, "conversion:complete:"+conversionID.String()); got != 1 {
		t.Fatalf("conversion complete ledger transactions = %d, want 1", got)
	}
	freshDeposit, err := service.GetCryptoDeposit(ctx, userID.String(), deposit.ID.String())
	if err != nil {
		t.Fatalf("GetCryptoDeposit: %v", err)
	}
	if freshDeposit.Status != models.CryptoDepositStatusCredited ||
		freshDeposit.LedgerTransactionID == nil ||
		freshDeposit.Conversion == nil || freshDeposit.Conversion.Status != models.WalletConversionStatusCompleted {
		t.Fatalf("credited deposit = %+v", freshDeposit)
	}
	if _, err := service.GetCryptoDeposit(ctx, otherUserID.String(), deposit.ID.String()); !errors.Is(err, ErrStablecoinDepositNotFound) {
		t.Fatalf("other user get deposit error = %v, want ErrStablecoinDepositNotFound", err)
	}

	// Repeating completion is idempotent and does not double credit.
	again, err := service.RefreshConversion(ctx, userID.String(), conversionID.String())
	if err != nil || again.Status != models.WalletConversionStatusCompleted {
		t.Fatalf("repeat RefreshConversion = %+v, %v", again, err)
	}
	assertWalletBalance(t, ctx, ledgerService, userID, models.CurrencyNGN, 0, expectedNGNMinor)
	if got := countLedgerTransactionsForKey(t, pool, "conversion:complete:"+conversionID.String()); got != 1 {
		t.Fatalf("repeat conversion ledger transactions = %d, want 1", got)
	}

	// Second deposit completes through the webhook reconciler path.
	conversionTransferID2 := flutterwaveTestTransactionID()
	provider.initiateFn = successfulConversion(conversionTransferID2)
	second, _, err := service.CreateCryptoDeposit(ctx, userID.String(), "USDT", "POLYGON", txHash2, 0)
	if err != nil {
		t.Fatalf("CreateCryptoDeposit second: %v", err)
	}
	secondExpected := int64(48_500_000 * 100 / 700)
	webhookResult := &flutterwave.TransferResult{
		ID:            conversionTransferID2,
		Reference:     second.Conversion.ProviderReference,
		Status:        "SUCCESSFUL",
		Currency:      "NGN",
		DebitCurrency: "USDT",
		AmountMinor:   secondExpected,
		FeeMinor:      1_500_000,
		FeeCurrency:   "USDT",
	}
	updated, changed, err := service.ApplyTransferWebhook(ctx, webhookResult)
	if err != nil || !changed || updated.Status != models.WalletConversionStatusCompleted {
		t.Fatalf("ApplyTransferWebhook = %+v changed=%v err=%v", updated, changed, err)
	}
	if _, changed, err := service.ApplyTransferWebhook(ctx, webhookResult); err != nil || changed {
		t.Fatalf("duplicate ApplyTransferWebhook changed=%v err=%v", changed, err)
	}
	assertWalletBalance(t, ctx, ledgerService, userID, models.CurrencyNGN, 0, expectedNGNMinor+secondExpected)

	deposits, err := service.ListCryptoDeposits(ctx, userID.String(), 20, 0)
	if err != nil || len(deposits.Deposits) != 2 {
		t.Fatalf("ListCryptoDeposits = %+v, %v", deposits, err)
	}
	conversions, err := service.ListConversions(ctx, userID.String(), 20, 0)
	if err != nil || len(conversions.Conversions) != 2 {
		t.Fatalf("ListConversions = %+v, %v", conversions, err)
	}
}

func TestIntegrationCryptoDepositUnsupportedCurrencyAndDisabled(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	ledgerRepo := repo.NewLedgerRepository(pool)
	ledgerService := NewLedgerService(ledgerRepo)
	txHash := "0x" + strings.ReplaceAll(uuid.New().String(), "-", "")
	provider := &fakeStablecoinProvider{
		enabled: true,
		statement: []flutterwave.WalletStatementTransaction{
			{Type: "C", Currency: "USDC", Reference: txHash, AmountMinor: 10_000_000},
		},
	}
	disabled := newStablecoinServiceForTest(pool, provider, ledgerRepo, ledgerService, false)
	userID := createLedgerTestUser(t, pool)
	if _, _, err := disabled.CreateCryptoDeposit(ctx, userID.String(), "USDC", "POLYGON", txHash, 0); !errors.Is(err, ErrStablecoinFundingDisabled) {
		t.Fatalf("disabled error = %v, want ErrStablecoinFundingDisabled", err)
	}

	service := newStablecoinServiceForTest(pool, provider, ledgerRepo, ledgerService, true)
	canadianUserID := createLedgerTestUserWithNationality(t, pool, "CA")
	config, err := service.GetDepositConfig(ctx, canadianUserID.String())
	if err != nil {
		t.Fatalf("GetDepositConfig Canadian user: %v", err)
	}
	if config.Enabled || len(config.DepositAddresses) != 0 {
		t.Fatalf("Canadian config = %+v, want disabled without addresses", config)
	}
	if _, _, err := service.CreateCryptoDeposit(ctx, canadianUserID.String(), "USDC", "POLYGON", txHash, 0); !errors.Is(err, ErrStablecoinUnsupportedCurrency) {
		t.Fatalf("Canadian deposit error = %v, want ErrStablecoinUnsupportedCurrency", err)
	}
}

func TestIntegrationCryptoDepositFailureMarksDepositFailed(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	ledgerRepo := repo.NewLedgerRepository(pool)
	ledgerService := NewLedgerService(ledgerRepo)
	txHash := "0x" + strings.ReplaceAll(uuid.New().String(), "-", "")
	provider := &fakeStablecoinProvider{
		enabled: true,
		statement: []flutterwave.WalletStatementTransaction{
			{Type: "C", Currency: "USDT", Reference: txHash, AmountMinor: 50_000_000},
		},
	}
	provider.feeFn = func(ctx context.Context, amountMinor int64, currency, debitCurrency, typ string) (*flutterwave.TransferFeeResult, error) {
		return &flutterwave.TransferFeeResult{FeeMinor: 750_000, Currency: "USDT"}, nil
	}
	provider.rateFn = func(ctx context.Context, destMinor int64, destCurrency, sourceCurrency string) (*flutterwave.TransferRateResult, error) {
		return &flutterwave.TransferRateResult{
			SourceCurrency: "USDT", SourceAmountMinor: 700,
			DestinationCurrency: "NGN", DestinationAmountMinor: 100, Rate: "1428.57",
		}, nil
	}
	provider.initiateFn = func(ctx context.Context, input flutterwave.InitiateTransferInput) (*flutterwave.TransferResult, error) {
		return nil, flutterwave.ErrInvalidRequest
	}
	service := newStablecoinServiceForTest(pool, provider, ledgerRepo, ledgerService, true)
	userID := createLedgerTestUser(t, pool)
	if _, _, err := service.CreateCryptoDeposit(ctx, userID.String(), "USDT", "POLYGON", txHash, 0); !errors.Is(err, ErrStablecoinProviderFailed) {
		t.Fatalf("provider failure error = %v, want ErrStablecoinProviderFailed", err)
	}
	row, err := repo.NewStablecoinRepository(pool).GetCryptoDepositByTx(
		ctx, models.PaymentProviderFlutterwave, "USDT", "POLYGON", txHash,
	)
	if err != nil {
		t.Fatalf("load failed deposit: %v", err)
	}
	if row.Status != models.CryptoDepositStatusFailed || row.FailureReason == nil {
		t.Fatalf("failed deposit = %+v", row)
	}
	if row.ConversionID != nil {
		if conv, err := repo.NewStablecoinRepository(pool).GetWalletConversionByID(ctx, *row.ConversionID); err != nil || conv.Status != models.WalletConversionStatusFailed {
			t.Fatalf("failed conversion = %+v, %v", conv, err)
		}
	}
	assertWalletBalance(t, ctx, ledgerService, userID, models.CurrencyNGN, 0, 0)
}

func TestIntegrationFlutterwaveWebhookCompletesCryptoDepositConversion(t *testing.T) {
	h := newFlutterwaveHarness(t)
	ctx := context.Background()
	txHash := "0x" + strings.ReplaceAll(uuid.New().String(), "-", "")
	provider := &fakeStablecoinProvider{
		enabled: true,
		statement: []flutterwave.WalletStatementTransaction{
			{Type: "C", Currency: "USDT", Reference: txHash, AmountMinor: 10_000_000},
		},
	}
	provider.feeFn = func(ctx context.Context, amountMinor int64, currency, debitCurrency, typ string) (*flutterwave.TransferFeeResult, error) {
		return &flutterwave.TransferFeeResult{FeeMinor: 150_000, Currency: "USDT"}, nil
	}
	provider.rateFn = func(ctx context.Context, destMinor int64, destCurrency, sourceCurrency string) (*flutterwave.TransferRateResult, error) {
		return &flutterwave.TransferRateResult{
			SourceCurrency: "USDT", SourceAmountMinor: 700,
			DestinationCurrency: "NGN", DestinationAmountMinor: 100, Rate: "1428.57",
		}, nil
	}
	transferID := flutterwaveTestTransactionID()
	provider.initiateFn = func(ctx context.Context, input flutterwave.InitiateTransferInput) (*flutterwave.TransferResult, error) {
		return &flutterwave.TransferResult{
			ID:            transferID,
			Reference:     input.Reference,
			Status:        "new",
			Currency:      "NGN",
			DebitCurrency: "USDT",
			AmountMinor:   input.AmountMinor,
			FeeMinor:      150_000,
			FeeCurrency:   "USDT",
		}, nil
	}
	service := newStablecoinServiceForTest(h.pool, provider, h.ledgerRepo, h.ledgerService, true)
	h.service.SetConversionReconciler(service)
	userID := createLedgerTestUser(t, h.pool)
	deposit, _, err := service.CreateCryptoDeposit(ctx, userID.String(), "USDT", "POLYGON", txHash, 0)
	if err != nil {
		t.Fatalf("CreateCryptoDeposit: %v", err)
	}
	const expectedNGNMinor int64 = 1_407_142
	if deposit.Conversion == nil || deposit.Conversion.DestinationAmountMinor != expectedNGNMinor {
		t.Fatalf("deposit conversion = %+v", deposit.Conversion)
	}
	h.provider.setVerifyTransfer(func(ctx context.Context, id int64) (*flutterwave.TransferResult, error) {
		if id != transferID {
			return nil, flutterwave.ErrNotFound
		}
		return &flutterwave.TransferResult{
			ID:            transferID,
			Reference:     deposit.Conversion.ProviderReference,
			Status:        "SUCCESSFUL",
			Currency:      "NGN",
			DebitCurrency: "USDT",
			AmountMinor:   expectedNGNMinor,
			FeeMinor:      150_000,
			FeeCurrency:   "USDT",
		}, nil
	})
	payload := flutterwaveTransferWebhookPayload(
		t,
		transferID,
		deposit.Conversion.ProviderReference,
		"SUCCESSFUL",
		"crypto-deposit-conversion",
	)
	if outcome, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash"); err != nil || outcome != models.FlutterwaveOutcomeQueued {
		t.Fatalf("HandleWebhook = %q, %v", outcome, err)
	}
	queued := h.enqueuer.queued()
	eventID := queued[len(queued)-1].eventID
	if err := h.service.ProcessWebhook(ctx, eventID); err != nil {
		t.Fatalf("ProcessWebhook: %v", err)
	}
	event := getWebhookEvent(t, ctx, h, eventID)
	if event.Status != models.FlutterwaveWebhookStatusProcessed ||
		event.Outcome == nil || *event.Outcome != models.FlutterwaveOutcomeConversionCompleted {
		t.Fatalf("processed conversion event = %+v", event)
	}
	assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, expectedNGNMinor)
	fresh, err := service.GetCryptoDeposit(ctx, userID.String(), deposit.ID.String())
	if err != nil {
		t.Fatalf("GetCryptoDeposit: %v", err)
	}
	if fresh.Status != models.CryptoDepositStatusCredited ||
		fresh.Conversion == nil || fresh.Conversion.Status != models.WalletConversionStatusCompleted ||
		fresh.Conversion.FeeMinor != 150_000 {
		t.Fatalf("credited deposit = %+v conversion=%+v", fresh, fresh.Conversion)
	}
}
