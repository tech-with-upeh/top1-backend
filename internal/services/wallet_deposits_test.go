package services

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"uuid"

	"top1/internal/models"
	"top1/internal/repo"
	"top1/internal/services/flutterwave"
)

type fakeDepositIntentLister struct {
	intents []models.PaymentIntent
	err     error
}

func (f *fakeDepositIntentLister) ListPaymentIntents(ctx context.Context, userID string, limit int, offset int) (*models.PaymentIntentListResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &models.PaymentIntentListResponse{PaymentIntents: f.intents, Limit: limit, Offset: offset}, nil
}

type fakeDepositVALister struct {
	deposits []models.FlutterwaveVirtualAccountDeposit
	err      error
}

func (f *fakeDepositVALister) ListDeposits(ctx context.Context, userID string, limit int, offset int) (*models.FlutterwaveVirtualAccountDepositListResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &models.FlutterwaveVirtualAccountDepositListResponse{Deposits: f.deposits, Limit: limit, Offset: offset}, nil
}

type fakeDepositCryptoLister struct {
	deposits []models.CryptoDeposit
	err      error
}

func (f *fakeDepositCryptoLister) ListCryptoDeposits(ctx context.Context, userID string, limit int, offset int) (*models.CryptoDepositListResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &models.CryptoDepositListResponse{Deposits: f.deposits, Limit: limit, Offset: offset}, nil
}

func TestWalletDepositServiceMergePaginationAndErrors(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	intentID := uuid.New()
	vaID := uuid.New()
	cryptoID := uuid.New()
	convID := uuid.New()
	providerTx := "flw-tx-1"
	vaRef := "FLW-VA-1"
	service := NewWalletDepositService(
		&fakeDepositIntentLister{intents: []models.PaymentIntent{{
			ID: intentID, Provider: models.PaymentProviderFlutterwave,
			TxRef: "top1-topup-1", Currency: "NGN", AmountMinor: 5000,
			Status:                models.PaymentIntentStatusSucceeded,
			ProviderTransactionID: &providerTx,
			CreatedAt:             now.Add(-2 * time.Minute), UpdatedAt: now,
		}}},
		&fakeDepositVALister{deposits: []models.FlutterwaveVirtualAccountDeposit{{
			ID: vaID, Provider: models.PaymentProviderFlutterwave,
			ProviderTransactionID: "va-tx-1", ProviderReference: &vaRef,
			TxRef: "top1-va-1", Currency: "NGN", AmountMinor: 7000,
			Status:    models.FlutterwaveVirtualAccountDepositStatusSucceeded,
			CreatedAt: now.Add(-1 * time.Minute), UpdatedAt: now,
		}}},
		&fakeDepositCryptoLister{deposits: []models.CryptoDeposit{{
			ID: cryptoID, Provider: models.PaymentProviderFlutterwave,
			Coin: "USDT", Network: "POLYGON", TxHash: "0xcrypto",
			AmountMinor: 3_000_000, Status: models.CryptoDepositStatusPending,
			ConversionID: &convID,
			CreatedAt:    now, UpdatedAt: now,
		}}},
	)
	userID := uuid.New().String()
	response, err := service.ListDeposits(context.Background(), userID, 20, 0)
	if err != nil {
		t.Fatalf("ListDeposits: %v", err)
	}
	if len(response.Deposits) != 3 {
		t.Fatalf("deposits = %+v", response.Deposits)
	}
	// Newest first: crypto, virtual account, fiat topup.
	if response.Deposits[0].ID != cryptoID || response.Deposits[0].Type != models.WalletDepositTypeCryptoDeposit ||
		response.Deposits[0].Method != "stablecoin" || response.Deposits[0].ConversionID == nil ||
		*response.Deposits[0].ConversionID != convID {
		t.Fatalf("first deposit = %+v", response.Deposits[0])
	}
	if response.Deposits[1].ID != vaID || response.Deposits[1].Type != models.WalletDepositTypeVirtualAccountDeposit ||
		response.Deposits[1].ProviderReference != vaRef || response.Deposits[1].Reference != "top1-va-1" {
		t.Fatalf("second deposit = %+v", response.Deposits[1])
	}
	if response.Deposits[2].ID != intentID || response.Deposits[2].Type != models.WalletDepositTypeFiatTopup ||
		response.Deposits[2].ProviderReference != providerTx || response.Deposits[2].Method != "checkout" {
		t.Fatalf("third deposit = %+v", response.Deposits[2])
	}

	page, err := service.ListDeposits(context.Background(), userID, 2, 1)
	if err != nil || len(page.Deposits) != 2 || page.Deposits[0].ID != vaID || page.Deposits[1].ID != intentID {
		t.Fatalf("page = %+v, err=%v", page, err)
	}
	empty, err := service.ListDeposits(context.Background(), userID, 10, 10)
	if err != nil || len(empty.Deposits) != 0 || empty.Deposits == nil {
		t.Fatalf("empty page = %+v, err=%v", empty, err)
	}
	if _, err := service.ListDeposits(context.Background(), "bad", 10, 0); !errors.Is(err, ErrWalletDepositInvalidUserID) {
		t.Fatalf("invalid user error = %v", err)
	}
	service.paymentIntents = &fakeDepositIntentLister{err: errors.New("db")}
	if _, err := service.ListDeposits(context.Background(), userID, 10, 0); err == nil {
		t.Fatal("expected lister error")
	}
}

func TestIntegrationWalletDepositsAggregatesFundingSources(t *testing.T) {
	h := newFlutterwaveHarness(t)
	ctx := context.Background()
	userID := createLedgerTestUser(t, h.pool)
	authRepo := repo.NewAuthRepository(h.pool)

	// Fiat top-up payment intent.
	checkoutProvider := &fakeCheckoutProvider{enabled: true}
	paymentService, _ := newPaymentIntentTestService(h.pool, checkoutProvider, testFlutterwaveRedirectURL)
	intent, _, err := paymentService.CreatePaymentIntent(ctx, userID.String(), 5000, "NGN", "deposit-list-"+uuid.New().String())
	if err != nil {
		t.Fatalf("CreatePaymentIntent: %v", err)
	}
	intentList, err := paymentService.ListPaymentIntents(ctx, userID.String(), 20, 0)
	if err != nil || len(intentList.PaymentIntents) != 1 || intentList.PaymentIntents[0].ID != intent.ID {
		t.Fatalf("ListPaymentIntents = %+v, %v", intentList, err)
	}
	if _, err := paymentService.ListPaymentIntents(ctx, "bad", 20, 0); !errors.Is(err, ErrPaymentIntentInvalidUserID) {
		t.Fatalf("invalid user list payment intents error = %v", err)
	}

	// NGN virtual account deposit.
	vaAccount := createActiveVirtualAccountTest(t, ctx, h, userID)
	vaDeposit, _, err := h.payments.GetOrCreateVirtualAccountDeposit(ctx, &models.FlutterwaveVirtualAccountDeposit{
		ID:                    uuid.New(),
		VirtualAccountID:      vaAccount.ID,
		UserID:                userID,
		Provider:              models.PaymentProviderFlutterwave,
		ProviderTransactionID: "va-tx-" + uuid.New().String(),
		TxRef:                 vaAccount.TxRef,
		Currency:              models.CurrencyNGN,
		AmountMinor:           9000,
	})
	if err != nil {
		t.Fatalf("GetOrCreateVirtualAccountDeposit: %v", err)
	}
	vaService := NewFlutterwaveVirtualAccountService(h.payments, authRepo, nil, "")
	vaList, err := vaService.ListDeposits(ctx, userID.String(), 20, 0)
	if err != nil || len(vaList.Deposits) != 1 || vaList.Deposits[0].ID != vaDeposit.ID {
		t.Fatalf("ListDeposits VA = %+v, %v", vaList, err)
	}
	if _, err := vaService.ListDeposits(ctx, "bad", 20, 0); !errors.Is(err, ErrVirtualAccountInvalidUserID) {
		t.Fatalf("invalid user VA list error = %v", err)
	}

	// External USDT deposit pending conversion.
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
	provider.initiateFn = func(ctx context.Context, input flutterwave.InitiateTransferInput) (*flutterwave.TransferResult, error) {
		return &flutterwave.TransferResult{
			ID: flutterwaveTestTransactionID(), Reference: input.Reference, Status: "new",
			Currency: "NGN", DebitCurrency: "USDT", AmountMinor: input.AmountMinor,
			FeeMinor: 150_000, FeeCurrency: "USDT",
		}, nil
	}
	stablecoinService := newStablecoinServiceForTest(h.pool, provider, h.ledgerRepo, h.ledgerService, true)
	if _, _, err := stablecoinService.CreateCryptoDeposit(ctx, userID.String(), "USDT", "POLYGON", txHash, 0); err != nil {
		t.Fatalf("CreateCryptoDeposit: %v", err)
	}

	depositService := NewWalletDepositService(paymentService, vaService, stablecoinService)
	response, err := depositService.ListDeposits(ctx, userID.String(), 20, 0)
	if err != nil {
		t.Fatalf("aggregate ListDeposits: %v", err)
	}
	if len(response.Deposits) != 3 {
		t.Fatalf("aggregate deposits = %+v", response.Deposits)
	}
	seen := map[string]bool{}
	for _, entry := range response.Deposits {
		seen[entry.Type] = true
	}
	for _, want := range []string{
		models.WalletDepositTypeFiatTopup,
		models.WalletDepositTypeVirtualAccountDeposit,
		models.WalletDepositTypeCryptoDeposit,
	} {
		if !seen[want] {
			t.Fatalf("missing deposit type %q in %+v", want, response.Deposits)
		}
	}
	firstPage, err := depositService.ListDeposits(ctx, userID.String(), 2, 0)
	if err != nil || len(firstPage.Deposits) != 2 {
		t.Fatalf("first page = %+v, %v", firstPage, err)
	}
	secondPage, err := depositService.ListDeposits(ctx, userID.String(), 2, 2)
	if err != nil || len(secondPage.Deposits) != 1 {
		t.Fatalf("second page = %+v, %v", secondPage, err)
	}
}
