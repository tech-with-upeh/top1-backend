package services

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"uuid"

	"top1/internal/models"
	"top1/internal/repo"
	"top1/internal/services/flutterwave"
)

type fakeMultiPayoutProvider struct {
	*fakePayoutProvider
	feeFn  func(context.Context, int64, string, string, string) (*flutterwave.TransferFeeResult, error)
	rateFn func(context.Context, int64, string, string) (*flutterwave.TransferRateResult, error)
}

func (f *fakeMultiPayoutProvider) GetTransferFee(
	ctx context.Context,
	amountMinor int64,
	currency string,
	debitCurrency string,
	transferType string,
) (*flutterwave.TransferFeeResult, error) {
	if f.feeFn != nil {
		return f.feeFn(ctx, amountMinor, currency, debitCurrency, transferType)
	}
	return &flutterwave.TransferFeeResult{Currency: currency}, nil
}

func (f *fakeMultiPayoutProvider) GetTransferRate(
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

func TestIntegrationCrossCurrencyFiatPayout(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	ledgerRepo := repo.NewLedgerRepository(pool)
	ledgerService := NewLedgerService(ledgerRepo)
	baseProvider := &fakePayoutProvider{enabled: true}
	provider := &fakeMultiPayoutProvider{fakePayoutProvider: baseProvider}
	service := NewPayoutService(
		repo.NewPayoutRepository(pool),
		ledgerRepo,
		ledgerService,
		provider,
		testPaymentsEncryptionKeyHex(),
		true,
		[]string{"NGN_BANK"},
		true,
		"",
	)
	userID := createLedgerTestUser(t, pool)
	const initial int64 = 100_000_000
	creditAvailableWallet(t, ctx, ledgerRepo, ledgerService, userID, models.CurrencyNGN, initial)

	provider.rateFn = func(ctx context.Context, destMinor int64, destCurrency, sourceCurrency string) (*flutterwave.TransferRateResult, error) {
		if destMinor != 10_000 || destCurrency != "USD" || sourceCurrency != "NGN" {
			t.Fatalf("rate query dest=%d %s source=%s", destMinor, destCurrency, sourceCurrency)
		}
		return &flutterwave.TransferRateResult{
			SourceCurrency:         "NGN",
			SourceAmountMinor:      15_000_000,
			DestinationCurrency:    "USD",
			DestinationAmountMinor: 10_000,
			Rate:                   "0.000666667",
		}, nil
	}
	provider.feeFn = func(ctx context.Context, amountMinor int64, currency, debitCurrency, typ string) (*flutterwave.TransferFeeResult, error) {
		if amountMinor != 10_000 || currency != "USD" || debitCurrency != "NGN" || typ != "account" {
			t.Fatalf("fee query amount=%d %s debit=%s type=%s", amountMinor, currency, debitCurrency, typ)
		}
		return &flutterwave.TransferFeeResult{FeeMinor: 100, Currency: "USD", FeeType: "value"}, nil
	}

	quote, err := service.QuotePayout(ctx, userID.String(), "", "USD", "bank", 10_000)
	if err != nil {
		t.Fatalf("QuotePayout cross-currency: %v", err)
	}
	if quote.SourceCurrency != "NGN" || quote.SourceAmountMinor != 15_000_000 ||
		quote.DestinationCurrency != "USD" || quote.DestinationAmountMinor != 10_000 ||
		quote.ProviderFeeMinor != 100 || quote.ProviderFeeCurrency != "USD" ||
		quote.RecipientAmountMinor != 10_000 || quote.Rate != "0.000666667" {
		t.Fatalf("quote = %+v", quote)
	}

	transferID := flutterwaveTestTransactionID()
	provider.initiateFn = func(ctx context.Context, input flutterwave.InitiateTransferInput) (*flutterwave.TransferResult, error) {
		if input.Currency != "USD" || input.DebitCurrency != "NGN" ||
			input.AmountMinor != 10_000 || input.AccountBank != "044" ||
			input.AccountNumber != "0690000031" || input.Reference == "" {
			t.Fatalf("initiate input = %+v", input)
		}
		return &flutterwave.TransferResult{
			ID:            transferID,
			Reference:     input.Reference,
			Status:        "new",
			Currency:      "USD",
			DebitCurrency: "NGN",
			AmountMinor:   10_000,
			FeeMinor:      100,
			FeeCurrency:   "USD",
		}, nil
	}
	key := "cross-currency-" + uuid.New().String()
	payout, created, err := service.CreatePayoutAdvanced(ctx, PayoutRequest{
		UserID:                 userID.String(),
		Currency:               "NGN",
		DestinationCurrency:    "USD",
		DestinationType:        "bank",
		DestinationAmountMinor: 10_000,
		Corridor:               "NGN_BANK",
		AccountBank:            "044",
		AccountNumber:          "0690000031",
		AccountName:            "USD User",
		IdempotencyKey:         key,
	})
	if err != nil || !created {
		t.Fatalf("CreatePayoutAdvanced cross-currency = %+v created=%v err=%v", payout, created, err)
	}
	if payout.Status != models.PayoutStatusProcessing ||
		payout.Currency != "NGN" || payout.AmountMinor != 15_000_000 ||
		payout.DestinationCurrency != "USD" || payout.DestinationType != "bank" ||
		payout.DestinationAmountMinor != 10_000 || payout.ProviderTransferID == nil {
		t.Fatalf("created cross-currency payout = %+v", payout)
	}
	assertWalletBalance(t, ctx, ledgerService, userID, models.CurrencyNGN, 0, initial-15_000_000)

	provider.verifyFn = func(ctx context.Context, id int64) (*flutterwave.TransferResult, error) {
		if id != transferID {
			return nil, flutterwave.ErrNotFound
		}
		return &flutterwave.TransferResult{
			ID:            transferID,
			Reference:     payout.ProviderReference,
			Status:        "SUCCESSFUL",
			Currency:      "USD",
			DebitCurrency: "NGN",
			AmountMinor:   10_000,
			FeeMinor:      100,
			FeeCurrency:   "USD",
		}, nil
	}
	paid, err := service.RefreshPayout(ctx, userID.String(), payout.ID.String())
	if err != nil {
		t.Fatalf("RefreshPayout cross-currency: %v", err)
	}
	if paid.Status != models.PayoutStatusPaid ||
		paid.FeeMinor != 100 || paid.FeeCurrency == nil || *paid.FeeCurrency != "USD" ||
		paid.CompletionLedgerTxID == nil || paid.CompletedAt == nil {
		t.Fatalf("paid cross-currency payout = %+v", paid)
	}
	assertWalletBalance(t, ctx, ledgerService, userID, models.CurrencyNGN, 0, initial-15_000_000)
	if got := countLedgerTransactionsForKey(t, pool, "payout:complete:"+payout.ID.String()); got != 1 {
		t.Fatalf("completion ledger transactions = %d, want 1", got)
	}
}

func TestIntegrationStablecoinPayoutTwoLegFlow(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	ledgerRepo := repo.NewLedgerRepository(pool)
	ledgerService := NewLedgerService(ledgerRepo)
	baseProvider := &fakePayoutProvider{enabled: true}
	provider := &fakeMultiPayoutProvider{fakePayoutProvider: baseProvider}
	service := NewPayoutService(
		repo.NewPayoutRepository(pool),
		ledgerRepo,
		ledgerService,
		provider,
		testPaymentsEncryptionKeyHex(),
		true,
		[]string{"NGN_BANK", "NGN_STABLECOIN"},
		true,
		"",
	)
	service.SetStablecoinMerchantID("6940672")
	userID := createLedgerTestUser(t, pool)
	const initial int64 = 50_000_000
	creditAvailableWallet(t, ctx, ledgerRepo, ledgerService, userID, models.CurrencyNGN, initial)

	provider.feeFn = func(ctx context.Context, amountMinor int64, currency, debitCurrency, typ string) (*flutterwave.TransferFeeResult, error) {
		switch typ {
		case "crypto":
			if amountMinor != 50_000_000 || currency != "USDT" || debitCurrency != "" {
				t.Fatalf("crypto fee query amount=%d %s debit=%s", amountMinor, currency, debitCurrency)
			}
			return &flutterwave.TransferFeeResult{FeeMinor: 1_500_000, Currency: "USDT", FeeType: "value"}, nil
		case "wallet":
			if currency != "USDT" || debitCurrency != "NGN" {
				t.Fatalf("wallet fee query currency=%s debit=%s", currency, debitCurrency)
			}
			return &flutterwave.TransferFeeResult{FeeMinor: 1_000_000, Currency: "USDT", FeeType: "percentage"}, nil
		default:
			t.Fatalf("unexpected fee type %s", typ)
			return nil, nil
		}
	}
	provider.rateFn = func(ctx context.Context, destMinor int64, destCurrency, sourceCurrency string) (*flutterwave.TransferRateResult, error) {
		if destMinor != 51_000_000 || destCurrency != "USDT" || sourceCurrency != "NGN" {
			t.Fatalf("rate query dest=%d %s source=%s", destMinor, destCurrency, sourceCurrency)
		}
		return &flutterwave.TransferRateResult{
			SourceCurrency:         "NGN",
			SourceAmountMinor:      7_650_000,
			DestinationCurrency:    "USDT",
			DestinationAmountMinor: 51_000_000,
			Rate:                   "0.000666667",
		}, nil
	}

	quote, err := service.QuotePayout(ctx, userID.String(), "", "USDT", "crypto", 50_000_000)
	if err != nil {
		t.Fatalf("QuotePayout stablecoin: %v", err)
	}
	if quote.SourceCurrency != "NGN" || quote.SourceAmountMinor != 7_650_000 ||
		quote.DestinationCurrency != "USDT" || quote.DestinationAmountMinor != 50_000_000 ||
		quote.ConversionAmountMinor != 51_000_000 || quote.ConversionFeeMinor != 1_000_000 ||
		quote.ConversionFeeCurrency != "USDT" || quote.ProviderFeeMinor != 1_500_000 ||
		quote.ProviderFeeCurrency != "USDT" || quote.RecipientAmountMinor != 48_500_000 {
		t.Fatalf("stablecoin quote = %+v", quote)
	}

	const address = "0x742d35Cc6634C0532925a3b844Bc454e4438f44e"
	conversionTransferID := flutterwaveTestTransactionID()
	finalTransferID := flutterwaveTestTransactionID()
	var conversionReference string
	initCalls := 0
	provider.initiateFn = func(ctx context.Context, input flutterwave.InitiateTransferInput) (*flutterwave.TransferResult, error) {
		initCalls++
		if initCalls == 1 {
			conversionReference = input.Reference
			if input.AccountBank != "flutterwave" || input.AccountNumber != "6940672" ||
				input.DebitCurrency != "NGN" || input.Currency != "USDT" ||
				input.AmountMinor != 51_000_000 || !strings.HasSuffix(input.Reference, "-conv") {
				t.Fatalf("conversion leg input = %+v", input)
			}
			return &flutterwave.TransferResult{
				ID:            conversionTransferID,
				Reference:     input.Reference,
				Status:        "new",
				Currency:      "USDT",
				DebitCurrency: "NGN",
				AmountMinor:   51_000_000,
				FeeMinor:      1_000_000,
				FeeCurrency:   "USDT",
			}, nil
		}
		if input.AccountBank != "POLYGON" || input.AccountNumber != address ||
			input.DebitCurrency != "" || input.Currency != "USDT" ||
			input.AmountMinor != 50_000_000 || strings.HasSuffix(input.Reference, "-conv") {
			t.Fatalf("final payout leg input = %+v", input)
		}
		return &flutterwave.TransferResult{
			ID:          finalTransferID,
			Reference:   input.Reference,
			Status:      "new",
			Currency:    "USDT",
			AmountMinor: 50_000_000,
			FeeMinor:    1_500_000,
			FeeCurrency: "USDT",
		}, nil
	}

	key := "crypto-payout-" + uuid.New().String()
	payout, created, err := service.CreatePayoutAdvanced(ctx, PayoutRequest{
		UserID:                 userID.String(),
		Currency:               "NGN",
		DestinationCurrency:    "USDT",
		DestinationType:        "crypto",
		DestinationAmountMinor: 50_000_000,
		Corridor:               "NGN_STABLECOIN",
		AccountBank:            "POLYGON",
		AccountNumber:          address,
		IdempotencyKey:         key,
	})
	if err != nil || !created {
		t.Fatalf("CreatePayoutAdvanced crypto = %+v created=%v err=%v", payout, created, err)
	}
	if payout.Status != models.PayoutStatusProcessing ||
		payout.Currency != "NGN" || payout.AmountMinor != 7_650_000 ||
		payout.DestinationCurrency != "USDT" || payout.DestinationType != "crypto" ||
		payout.DestinationAmountMinor != 50_000_000 ||
		payout.ConversionAmountMinor != 51_000_000 ||
		payout.ConversionTransferID == nil || *payout.ConversionTransferID != strconv.FormatInt(conversionTransferID, 10) ||
		payout.ProviderTransferID != nil {
		t.Fatalf("created crypto payout = %+v", payout)
	}
	assertWalletBalance(t, ctx, ledgerService, userID, models.CurrencyNGN, 0, initial-7_650_000)
	if conversionReference == "" {
		t.Fatal("conversion reference was not captured")
	}

	conversionResult := &flutterwave.TransferResult{
		ID:            conversionTransferID,
		Reference:     conversionReference,
		Status:        "SUCCESSFUL",
		Currency:      "USDT",
		DebitCurrency: "NGN",
		AmountMinor:   51_000_000,
		FeeMinor:      1_000_000,
		FeeCurrency:   "USDT",
	}
	afterConversion, changed, err := service.ApplyTransferWebhook(ctx, conversionResult)
	if err != nil || !changed {
		t.Fatalf("conversion webhook = %+v changed=%v err=%v", afterConversion, changed, err)
	}
	if afterConversion.Status != models.PayoutStatusProcessing ||
		afterConversion.ProviderTransferID == nil || *afterConversion.ProviderTransferID != strconv.FormatInt(finalTransferID, 10) ||
		afterConversion.ConversionFeeMinor != 1_000_000 ||
		afterConversion.ConversionFeeCurrency == nil || *afterConversion.ConversionFeeCurrency != "USDT" ||
		afterConversion.ConversionAmountMinor != 51_000_000 ||
		initCalls != 2 {
		t.Fatalf("payout after conversion webhook = %+v initCalls=%d", afterConversion, initCalls)
	}
	assertWalletBalance(t, ctx, ledgerService, userID, models.CurrencyNGN, 0, initial-7_650_000)

	// Duplicate conversion webhook is an idempotent no-op and does not
	// initiate another payout leg.
	if _, changed, err := service.ApplyTransferWebhook(ctx, conversionResult); err != nil || changed || initCalls != 2 {
		t.Fatalf("duplicate conversion webhook changed=%v initCalls=%d err=%v", changed, initCalls, err)
	}

	finalResult := &flutterwave.TransferResult{
		ID:          finalTransferID,
		Reference:   afterConversion.ProviderReference,
		Status:      "SUCCESSFUL",
		Currency:    "USDT",
		AmountMinor: 50_000_000,
		FeeMinor:    1_500_000,
		FeeCurrency: "USDT",
	}
	paid, changed, err := service.ApplyTransferWebhook(ctx, finalResult)
	if err != nil || !changed {
		t.Fatalf("final payout webhook = %+v changed=%v err=%v", paid, changed, err)
	}
	if paid.Status != models.PayoutStatusPaid ||
		paid.FeeMinor != 1_500_000 || paid.FeeCurrency == nil || *paid.FeeCurrency != "USDT" ||
		paid.ConversionFeeMinor != 1_000_000 ||
		paid.ConversionFeeCurrency == nil || *paid.ConversionFeeCurrency != "USDT" ||
		paid.CompletionLedgerTxID == nil || paid.CompletedAt == nil {
		t.Fatalf("paid crypto payout = %+v", paid)
	}
	assertWalletBalance(t, ctx, ledgerService, userID, models.CurrencyNGN, 0, initial-7_650_000)
	if got := countLedgerTransactionsForKey(t, pool, "payout:complete:"+payout.ID.String()); got != 1 {
		t.Fatalf("completion ledger transactions = %d, want 1", got)
	}
	if _, changed, err := service.ApplyTransferWebhook(ctx, finalResult); err != nil || changed {
		t.Fatalf("duplicate final webhook changed=%v err=%v", changed, err)
	}
	assertWalletBalance(t, ctx, ledgerService, userID, models.CurrencyNGN, 0, initial-7_650_000)
	if got := countLedgerTransactionsForKey(t, pool, "payout:complete:"+payout.ID.String()); got != 1 {
		t.Fatalf("duplicate completion ledger transactions = %d, want 1", got)
	}
	ledgers, err := service.ListPayouts(ctx, userID.String(), 20, 0)
	if err != nil || len(ledgers.Payouts) != 1 || ledgers.Payouts[0].ID != payout.ID {
		t.Fatalf("ListPayouts = %+v, %v", ledgers, err)
	}
}

func TestIntegrationStablecoinPayoutFailedConversionReleasesReservation(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	ledgerRepo := repo.NewLedgerRepository(pool)
	ledgerService := NewLedgerService(ledgerRepo)
	baseProvider := &fakePayoutProvider{enabled: true}
	provider := &fakeMultiPayoutProvider{fakePayoutProvider: baseProvider}
	service := NewPayoutService(
		repo.NewPayoutRepository(pool),
		ledgerRepo,
		ledgerService,
		provider,
		testPaymentsEncryptionKeyHex(),
		true,
		[]string{"NGN_STABLECOIN"},
		true,
		"",
	)
	service.SetStablecoinMerchantID("6940672")
	userID := createLedgerTestUser(t, pool)
	const initial int64 = 20_000_000
	creditAvailableWallet(t, ctx, ledgerRepo, ledgerService, userID, models.CurrencyNGN, initial)
	provider.feeFn = func(ctx context.Context, amountMinor int64, currency, debitCurrency, typ string) (*flutterwave.TransferFeeResult, error) {
		return &flutterwave.TransferFeeResult{FeeMinor: 250_000, Currency: "USDC"}, nil
	}
	provider.rateFn = func(ctx context.Context, destMinor int64, destCurrency, sourceCurrency string) (*flutterwave.TransferRateResult, error) {
		return &flutterwave.TransferRateResult{
			SourceCurrency: "NGN", SourceAmountMinor: 5_000_000,
			DestinationCurrency: "USDC", DestinationAmountMinor: destMinor, Rate: "0.000666",
		}, nil
	}
	conversionID := flutterwaveTestTransactionID()
	var convRef string
	provider.initiateFn = func(ctx context.Context, input flutterwave.InitiateTransferInput) (*flutterwave.TransferResult, error) {
		convRef = input.Reference
		return &flutterwave.TransferResult{
			ID:            conversionID,
			Reference:     input.Reference,
			Status:        "new",
			Currency:      "USDC",
			DebitCurrency: "NGN",
			AmountMinor:   input.AmountMinor,
			FeeCurrency:   "USDC",
		}, nil
	}
	payout, _, err := service.CreatePayoutAdvanced(ctx, PayoutRequest{
		UserID:                 userID.String(),
		Currency:               "NGN",
		DestinationCurrency:    "USDC",
		DestinationType:        "crypto",
		DestinationAmountMinor: 5_000_000,
		Corridor:               "NGN_STABLECOIN",
		AccountBank:            "POLYGON",
		AccountNumber:          "0x742d35Cc6634C0532925a3b844Bc454e4438f44e",
		IdempotencyKey:         "failed-conversion-" + uuid.New().String(),
	})
	if err != nil {
		t.Fatalf("CreatePayoutAdvanced: %v", err)
	}
	assertWalletBalance(t, ctx, ledgerService, userID, models.CurrencyNGN, 0, initial-payout.AmountMinor)
	failed, changed, err := service.ApplyTransferWebhook(ctx, &flutterwave.TransferResult{
		ID:            conversionID,
		Reference:     convRef,
		Status:        "FAILED",
		Currency:      "USDC",
		DebitCurrency: "NGN",
		AmountMinor:   payout.ConversionAmountMinor,
		FeeCurrency:   "USDC",
	})
	if err != nil || !changed {
		t.Fatalf("failed conversion webhook = %+v changed=%v err=%v", failed, changed, err)
	}
	if failed.Status != models.PayoutStatusFailed || failed.ReleaseLedgerTxID == nil {
		t.Fatalf("failed payout = %+v", failed)
	}
	assertWalletBalance(t, ctx, ledgerService, userID, models.CurrencyNGN, 0, initial)
	if got := countLedgerTransactionsForKey(t, pool, "payout:release:"+payout.ID.String()); got != 1 {
		t.Fatalf("release ledger transactions = %d, want 1", got)
	}
}

func TestIntegrationPayoutCorridorInferenceAndDetailedErrors(t *testing.T) {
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
		[]string{"GHS_BANK", "NGN_BANK"},
		false,
		"",
	)
	ghUserID := createLedgerTestUserWithNationality(t, pool, "GH")
	const initial int64 = 5_000_000
	creditAvailableWallet(t, ctx, ledgerRepo, ledgerService, ghUserID, models.CurrencyGHS, initial)

	payout, created, err := service.CreatePayoutAdvanced(ctx, PayoutRequest{
		UserID:         ghUserID.String(),
		AmountMinor:    10_000,
		Currency:       "GHS",
		AccountBank:    "GH001",
		AccountNumber:  "0123456789",
		AccountName:    "Ghana User",
		IdempotencyKey: "infer-ghs-bank-" + uuid.New().String(),
	})
	if err != nil || !created {
		t.Fatalf("Create inferred GHS_BANK payout = %+v created=%v err=%v", payout, created, err)
	}
	if payout.Corridor != "GHS_BANK" ||
		payout.Currency != models.CurrencyGHS ||
		payout.DestinationCurrency != models.CurrencyGHS ||
		payout.DestinationType != models.PayoutDestinationTypeBank ||
		payout.Status != models.PayoutStatusPaid {
		t.Fatalf("inferred GHS_BANK payout = %+v", payout)
	}
	assertWalletBalance(t, ctx, ledgerService, ghUserID, models.CurrencyGHS, 0, initial-10_000)

	_, _, err = service.CreatePayoutAdvanced(ctx, PayoutRequest{
		UserID:        ghUserID.String(),
		AmountMinor:   10_000,
		Currency:      "GHS",
		Corridor:      "NGN_BANK",
		AccountBank:   "GH001",
		AccountNumber: "0123456789",
		AccountName:   "Ghana User",
	})
	if !errors.Is(err, ErrPayoutCorridorNotAllowed) {
		t.Fatalf("wrong source corridor error = %v, want ErrPayoutCorridorNotAllowed", err)
	}
	var corridorErr *PayoutCorridorError
	if !errors.As(err, &corridorErr) {
		t.Fatalf("error type = %T, want *PayoutCorridorError", err)
	}
	if corridorErr.Required != "GHS_BANK" || !strings.Contains(corridorErr.Reason, "prefix") {
		t.Fatalf("corridor error = %+v", corridorErr)
	}
	if len(corridorErr.Allowed) != 2 || corridorErr.Allowed[0] != "GHS_BANK" || corridorErr.Allowed[1] != "NGN_BANK" {
		t.Fatalf("corridor allowed = %+v", corridorErr.Allowed)
	}

	_, _, err = service.CreatePayoutAdvanced(ctx, PayoutRequest{
		UserID:        ghUserID.String(),
		AmountMinor:   10_000,
		Currency:      "GHS",
		Corridor:      "EUR_BANK",
		AccountBank:   "GH001",
		AccountNumber: "0123456789",
		AccountName:   "Ghana User",
	})
	if !errors.Is(err, ErrPayoutCorridorNotAllowed) {
		t.Fatalf("unconfigured corridor error = %v", err)
	}
	if !errors.As(err, &corridorErr) || corridorErr.Required != "GHS_BANK" {
		t.Fatalf("unconfigured corridor detail = %+v", err)
	}
}

func TestIntegrationStablecoinPayoutInfersCorridor(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	ledgerRepo := repo.NewLedgerRepository(pool)
	ledgerService := NewLedgerService(ledgerRepo)
	baseProvider := &fakePayoutProvider{enabled: true}
	provider := &fakeMultiPayoutProvider{fakePayoutProvider: baseProvider}
	service := NewPayoutService(
		repo.NewPayoutRepository(pool),
		ledgerRepo,
		ledgerService,
		provider,
		testPaymentsEncryptionKeyHex(),
		true,
		[]string{"GHS_STABLECOIN"},
		true,
		"",
	)
	service.SetStablecoinMerchantID("200831751")
	userID := createLedgerTestUserWithNationality(t, pool, "GH")
	const initial int64 = 5_000_000
	creditAvailableWallet(t, ctx, ledgerRepo, ledgerService, userID, models.CurrencyGHS, initial)
	provider.feeFn = func(ctx context.Context, amountMinor int64, currency, debitCurrency, typ string) (*flutterwave.TransferFeeResult, error) {
		if currency != "USDT" {
			t.Fatalf("fee currency = %s", currency)
		}
		if typ == "crypto" {
			return &flutterwave.TransferFeeResult{FeeMinor: 100_000, Currency: "USDT"}, nil
		}
		return &flutterwave.TransferFeeResult{FeeMinor: 50_000, Currency: "USDT"}, nil
	}
	provider.rateFn = func(ctx context.Context, destMinor int64, destCurrency, sourceCurrency string) (*flutterwave.TransferRateResult, error) {
		if destCurrency != "USDT" || sourceCurrency != "GHS" {
			t.Fatalf("rate %s -> %s", sourceCurrency, destCurrency)
		}
		return &flutterwave.TransferRateResult{
			SourceCurrency: "GHS", SourceAmountMinor: 2_000_000,
			DestinationCurrency: "USDT", DestinationAmountMinor: destMinor, Rate: "0.0025",
		}, nil
	}
	provider.initiateFn = func(ctx context.Context, input flutterwave.InitiateTransferInput) (*flutterwave.TransferResult, error) {
		if !strings.HasSuffix(input.Reference, "-conv") {
			t.Fatalf("unexpected initiate reference %s", input.Reference)
		}
		return &flutterwave.TransferResult{
			ID:            flutterwaveTestTransactionID(),
			Reference:     input.Reference,
			Status:        "new",
			Currency:      "USDT",
			DebitCurrency: "GHS",
			AmountMinor:   input.AmountMinor,
			FeeCurrency:   "USDT",
		}, nil
	}
	payout, created, err := service.CreatePayoutAdvanced(ctx, PayoutRequest{
		UserID:                 userID.String(),
		Currency:               "GHS",
		DestinationCurrency:    "USDT",
		DestinationType:        "crypto",
		DestinationAmountMinor: 5_000_000,
		AccountBank:            "POLYGON",
		AccountNumber:          "0x742d35Cc6634C0532925a3b844Bc454e4438f44e",
		IdempotencyKey:         "infer-ghs-crypto-" + uuid.New().String(),
	})
	if err != nil || !created {
		t.Fatalf("Create inferred GHS_STABLECOIN payout = %+v created=%v err=%v", payout, created, err)
	}
	if payout.Corridor != "GHS_STABLECOIN" ||
		payout.Currency != models.CurrencyGHS ||
		payout.DestinationCurrency != "USDT" ||
		payout.DestinationType != models.PayoutDestinationTypeCrypto ||
		payout.Status != models.PayoutStatusProcessing {
		t.Fatalf("inferred stablecoin payout = %+v", payout)
	}
	assertWalletBalance(t, ctx, ledgerService, userID, models.CurrencyGHS, 0, initial-2_000_000)
}

func TestPayoutConversionReferenceKeepsSuffixAtEnd(t *testing.T) {
	id := uuid.New()
	payout := &models.Payout{
		ID:                id,
		ProviderReference: "top1-payout-" + id.String() + "_PMCKDU_1",
	}
	got := payoutConversionReference(payout)
	want := "top1-payout-" + id.String() + "-conv_PMCKDU_1"
	if got != want {
		t.Fatalf("payoutConversionReference = %q, want %q", got, want)
	}
	if !strings.HasSuffix(got, "_PMCKDU_1") {
		t.Fatalf("conversion reference suffix was not preserved: %q", got)
	}
}
