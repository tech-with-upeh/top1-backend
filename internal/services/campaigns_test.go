package services

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"uuid"

	"top1/internal/models"
	"top1/internal/repo"
)

func campaignTestService(
	t *testing.T,
	ledgerRepo *repo.LedgerRepository,
	ledgerService *LedgerService,
	campaigns *repo.CampaignRepository,
	authRepo *repo.AuthRepository,
) *CampaignService {
	t.Helper()
	return NewCampaignService(campaigns, ledgerRepo, ledgerService, authRepo)
}

func creditAvailableWallet(
	t *testing.T,
	ctx context.Context,
	ledgerRepo *repo.LedgerRepository,
	ledgerService *LedgerService,
	userID uuid.UUID,
	currency string,
	amount int64,
) {
	t.Helper()
	if _, err := ledgerRepo.EnsureUserWallets(ctx, userID); err != nil {
		t.Fatalf("ensure user wallets: %v", err)
	}
	_, availableAccountID, err := ledgerRepo.GetWalletAccountIDs(ctx, userID, currency)
	if err != nil {
		t.Fatalf("get wallet accounts: %v", err)
	}
	clearingAccount, err := ledgerService.EnsureAccount(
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
	if _, _, err := ledgerService.Post(ctx, PostingRequest{
		IdempotencyKey: "test:credit-available:" + uuid.New().String(),
		Description:    "Test credit to available balance",
		Currency:       currency,
		Entries: []PostingEntry{
			{
				AccountID:   clearingAccount.ID,
				Direction:   models.LedgerDirectionDebit,
				AmountMinor: amount,
			},
			{
				AccountID:   availableAccountID,
				Direction:   models.LedgerDirectionCredit,
				AmountMinor: amount,
			},
		},
	}); err != nil {
		t.Fatalf("credit available wallet: %v", err)
	}
}

func campaignReserveBalance(
	t *testing.T,
	ctx context.Context,
	ledgerService *LedgerService,
	campaign *models.Campaign,
) int64 {
	t.Helper()
	account, err := ledgerService.EnsureAccount(
		ctx,
		repo.CampaignReserveAccountKey(campaign.ID, campaign.Currency),
		models.LedgerAccountTypeCampaignReserve,
		campaign.Currency,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("ensure campaign reserve: %v", err)
	}
	return account.BalanceMinor
}

func TestIntegrationCampaignCreateFundAwardClose(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	ledgerRepo := repo.NewLedgerRepository(pool)
	ledgerService := NewLedgerService(ledgerRepo)
	campaignRepo := repo.NewCampaignRepository(pool)
	authRepo := repo.NewAuthRepository(pool)
	service := campaignTestService(t, ledgerRepo, ledgerService, campaignRepo, authRepo)
	adminID := createLedgerTestUser(t, pool)
	ownerID := createLedgerTestUser(t, pool)
	creatorID := createLedgerTestUser(t, pool)
	otherUserID := createLedgerTestUser(t, pool)

	if _, err := service.CreateCampaign(ctx, "bad", "Title", "", "NGN", 1000); !errors.Is(err, ErrCampaignInvalidUserID) {
		t.Fatalf("invalid owner error = %v, want ErrCampaignInvalidUserID", err)
	}
	for _, tc := range []struct {
		title, desc, currency string
		budget                int64
		wantErr               error
	}{
		{"", "", "NGN", 1000, ErrCampaignInvalidTitle},
		{"Title", "", "GBP", 1000, ErrCampaignInvalidCurrency},
		{"Title", "", "NGN", CampaignMinBudgetMinor - 1, ErrCampaignInvalidBudget},
		{"Title", "", "NGN", CampaignMaxBudgetMinor + 1, ErrCampaignInvalidBudget},
	} {
		if _, err := service.CreateCampaign(ctx, ownerID.String(), tc.title, tc.desc, tc.currency, tc.budget); !errors.Is(err, tc.wantErr) {
			t.Fatalf("create validation error = %v, want %v", err, tc.wantErr)
		}
	}

	const budget int64 = 50000
	campaign, err := service.CreateCampaign(ctx, ownerID.String(), " Summer launch ", " Creator campaign ", "ngn", budget)
	if err != nil {
		t.Fatalf("CreateCampaign: %v", err)
	}
	if campaign.OwnerUserID != ownerID ||
		campaign.Title != "Summer launch" ||
		campaign.Currency != models.CurrencyNGN ||
		campaign.BudgetMinor != budget ||
		campaign.Status != models.CampaignStatusDraft ||
		campaign.FundedMinor != 0 ||
		campaign.AllocatedMinor != 0 ||
		campaign.RefundedMinor != 0 {
		t.Fatalf("created campaign = %+v", campaign)
	}
	if _, err := service.GetCampaign(ctx, otherUserID.String(), campaign.ID.String()); !errors.Is(err, ErrCampaignNotFound) {
		t.Fatalf("other user get error = %v, want ErrCampaignNotFound", err)
	}
	if _, err := service.FundCampaign(ctx, otherUserID.String(), campaign.ID.String()); !errors.Is(err, ErrCampaignNotFound) {
		t.Fatalf("other user fund error = %v, want ErrCampaignNotFound", err)
	}

	// Funding without available balance fails and leaves the campaign draft.
	if _, err := service.FundCampaign(ctx, ownerID.String(), campaign.ID.String()); !errors.Is(err, ErrCampaignInsufficientFunds) {
		t.Fatalf("unfunded balance error = %v, want ErrCampaignInsufficientFunds", err)
	}
	draft, err := service.GetCampaign(ctx, ownerID.String(), campaign.ID.String())
	if err != nil {
		t.Fatalf("get draft campaign: %v", err)
	}
	if draft.Status != models.CampaignStatusDraft || draft.FundedMinor != 0 {
		t.Fatalf("campaign after failed funding = %+v", draft)
	}

	creditAvailableWallet(t, ctx, ledgerRepo, ledgerService, ownerID, models.CurrencyNGN, 100000)
	funded, err := service.FundCampaign(ctx, ownerID.String(), campaign.ID.String())
	if err != nil {
		t.Fatalf("FundCampaign: %v", err)
	}
	if funded.Status != models.CampaignStatusActive || funded.FundedMinor != budget {
		t.Fatalf("funded campaign = %+v", funded)
	}
	if got := campaignReserveBalance(t, ctx, ledgerService, funded); got != budget {
		t.Fatalf("campaign reserve balance = %d, want %d", got, budget)
	}
	assertWalletBalance(t, ctx, ledgerService, ownerID, models.CurrencyNGN, 0, 50000)
	if got := countLedgerTransactionsForKey(t, pool, "campaign:fund:"+campaign.ID.String()); got != 1 {
		t.Fatalf("campaign fund ledger transactions = %d, want 1", got)
	}

	// Repeating funding is idempotent and does not post again.
	again, err := service.FundCampaign(ctx, ownerID.String(), campaign.ID.String())
	if err != nil {
		t.Fatalf("repeat FundCampaign: %v", err)
	}
	if again.ID != funded.ID || again.FundedMinor != budget {
		t.Fatalf("repeat funded campaign = %+v", again)
	}
	assertWalletBalance(t, ctx, ledgerService, ownerID, models.CurrencyNGN, 0, 50000)
	if got := countLedgerTransactionsForKey(t, pool, "campaign:fund:"+campaign.ID.String()); got != 1 {
		t.Fatalf("campaign fund ledger transactions after repeat = %d, want 1", got)
	}

	if _, _, err := service.AwardCampaign(ctx, adminID.String(), campaign.ID.String(), uuid.New().String(), 10000, ""); !errors.Is(err, ErrCampaignCreatorNotFound) {
		t.Fatalf("missing creator error = %v, want ErrCampaignCreatorNotFound", err)
	}

	const firstAwardAmount int64 = 20000
	awardKey := "award-" + uuid.New().String()
	award, created, err := service.AwardCampaign(
		ctx,
		adminID.String(),
		campaign.ID.String(),
		creatorID.String(),
		firstAwardAmount,
		awardKey,
	)
	if err != nil {
		t.Fatalf("AwardCampaign: %v", err)
	}
	if !created ||
		award.Status != models.CampaignAwardStatusReleased ||
		award.CampaignID != campaign.ID ||
		award.CreatorUserID != creatorID ||
		award.Currency != models.CurrencyNGN ||
		award.AmountMinor != firstAwardAmount ||
		award.LedgerTransactionID == nil ||
		award.ReleasedAt == nil {
		t.Fatalf("released award = %+v, created %v", award, created)
	}
	if got := campaignReserveBalance(t, ctx, ledgerService, funded); got != budget-firstAwardAmount {
		t.Fatalf("campaign reserve after award = %d, want %d", got, budget-firstAwardAmount)
	}
	assertWalletBalance(t, ctx, ledgerService, creatorID, models.CurrencyNGN, 0, firstAwardAmount)
	if got := countLedgerTransactionsForKey(t, pool, "campaign:award:"+award.ID.String()); got != 1 {
		t.Fatalf("award ledger transactions = %d, want 1", got)
	}
	reloaded, err := service.GetCampaign(ctx, ownerID.String(), campaign.ID.String())
	if err != nil {
		t.Fatalf("reload campaign after award: %v", err)
	}
	if reloaded.AllocatedMinor != firstAwardAmount {
		t.Fatalf("allocated_minor = %d, want %d", reloaded.AllocatedMinor, firstAwardAmount)
	}

	replayed, created, err := service.AwardCampaign(
		ctx,
		adminID.String(),
		campaign.ID.String(),
		creatorID.String(),
		firstAwardAmount,
		awardKey,
	)
	if err != nil {
		t.Fatalf("replay AwardCampaign: %v", err)
	}
	if created || replayed.ID != award.ID {
		t.Fatalf("replayed award = %+v, created %v", replayed, created)
	}
	if _, _, err := service.AwardCampaign(
		ctx,
		adminID.String(),
		campaign.ID.String(),
		creatorID.String(),
		firstAwardAmount+1,
		awardKey,
	); !errors.Is(err, ErrCampaignAwardConflict) {
		t.Fatalf("award conflict error = %v, want ErrCampaignAwardConflict", err)
	}
	if _, _, err := service.AwardCampaign(
		ctx,
		adminID.String(),
		campaign.ID.String(),
		creatorID.String(),
		budget-firstAwardAmount+1,
		"too-large-"+uuid.New().String(),
	); !errors.Is(err, ErrCampaignAllocationExceeded) {
		t.Fatalf("over-allocation error = %v, want ErrCampaignAllocationExceeded", err)
	}
	assertWalletBalance(t, ctx, ledgerService, creatorID, models.CurrencyNGN, 0, firstAwardAmount)

	// Concurrent awards cannot over-allocate the remaining budget.
	const remaining int64 = budget - firstAwardAmount
	results := make([]error, 2)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			_, _, results[index] = service.AwardCampaign(
				ctx,
				adminID.String(),
				campaign.ID.String(),
				creatorID.String(),
				remaining,
				fmt.Sprintf("concurrent-award-%d-%s", index, uuid.New().String()),
			)
		}(i)
	}
	close(start)
	wg.Wait()
	successes := 0
	for _, err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, ErrCampaignAllocationExceeded):
		default:
			t.Fatalf("concurrent award unexpected error: %v", err)
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent award successes = %d, want 1", successes)
	}
	assertWalletBalance(t, ctx, ledgerService, creatorID, models.CurrencyNGN, 0, budget)
	if got := campaignReserveBalance(t, ctx, ledgerService, funded); got != 0 {
		t.Fatalf("reserve after full allocation = %d, want 0", got)
	}

	awards, err := service.ListCampaignAwards(ctx, ownerID.String(), campaign.ID.String(), 20, 0)
	if err != nil {
		t.Fatalf("ListCampaignAwards: %v", err)
	}
	if len(awards.Awards) != 2 {
		t.Fatalf("awards count = %d, want 2", len(awards.Awards))
	}
	if _, err := service.ListCampaignAwards(ctx, otherUserID.String(), campaign.ID.String(), 20, 0); !errors.Is(err, ErrCampaignNotFound) {
		t.Fatalf("other user list awards error = %v, want ErrCampaignNotFound", err)
	}

	closed, err := service.CloseCampaign(ctx, ownerID.String(), campaign.ID.String())
	if err != nil {
		t.Fatalf("CloseCampaign fully allocated: %v", err)
	}
	if closed.Status != models.CampaignStatusClosed ||
		closed.FundedMinor != budget ||
		closed.AllocatedMinor != budget ||
		closed.RefundedMinor != 0 {
		t.Fatalf("closed fully allocated campaign = %+v", closed)
	}
	if _, _, err := service.AwardCampaign(ctx, adminID.String(), campaign.ID.String(), creatorID.String(), 1, ""); !errors.Is(err, ErrCampaignNotActive) {
		t.Fatalf("award closed campaign error = %v, want ErrCampaignNotActive", err)
	}
	list, err := service.ListCampaigns(ctx, ownerID.String(), 20, 0)
	if err != nil {
		t.Fatalf("ListCampaigns: %v", err)
	}
	if len(list.Campaigns) != 1 || list.Limit != 20 || list.Offset != 0 {
		t.Fatalf("campaign list = %+v", list)
	}
}

func TestIntegrationCampaignRefundAndDraftClose(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	ledgerRepo := repo.NewLedgerRepository(pool)
	ledgerService := NewLedgerService(ledgerRepo)
	campaignRepo := repo.NewCampaignRepository(pool)
	authRepo := repo.NewAuthRepository(pool)
	service := campaignTestService(t, ledgerRepo, ledgerService, campaignRepo, authRepo)
	ownerID := createLedgerTestUser(t, pool)
	creatorID := createLedgerTestUser(t, pool)
	adminID := createLedgerTestUser(t, pool)

	// Draft campaign closes without any ledger posting.
	draft, err := service.CreateCampaign(ctx, ownerID.String(), "Draft", "", "NGN", 5000)
	if err != nil {
		t.Fatalf("create draft: %v", err)
	}
	closedDraft, err := service.CloseCampaign(ctx, ownerID.String(), draft.ID.String())
	if err != nil {
		t.Fatalf("close draft: %v", err)
	}
	if closedDraft.Status != models.CampaignStatusClosed || closedDraft.RefundedMinor != 0 {
		t.Fatalf("closed draft = %+v", closedDraft)
	}

	// Active campaign refunds unallocated escrow and is idempotent on repeat.
	const budget int64 = 40000
	const awardAmount int64 = 15000
	creditAvailableWallet(t, ctx, ledgerRepo, ledgerService, ownerID, models.CurrencyNGN, budget)
	campaign, err := service.CreateCampaign(ctx, ownerID.String(), "Refundable", "", "NGN", budget)
	if err != nil {
		t.Fatalf("create refundable campaign: %v", err)
	}
	funded, err := service.FundCampaign(ctx, ownerID.String(), campaign.ID.String())
	if err != nil {
		t.Fatalf("fund campaign: %v", err)
	}
	if _, _, err := service.AwardCampaign(
		ctx,
		adminID.String(),
		funded.ID.String(),
		creatorID.String(),
		awardAmount,
		"refund-award-"+uuid.New().String(),
	); err != nil {
		t.Fatalf("award campaign: %v", err)
	}
	assertWalletBalance(t, ctx, ledgerService, ownerID, models.CurrencyNGN, 0, 0)

	closed, err := service.CloseCampaign(ctx, ownerID.String(), campaign.ID.String())
	if err != nil {
		t.Fatalf("close active campaign: %v", err)
	}
	const wantRefund int64 = budget - awardAmount
	if closed.Status != models.CampaignStatusClosed ||
		closed.FundedMinor != budget ||
		closed.AllocatedMinor != awardAmount ||
		closed.RefundedMinor != wantRefund {
		t.Fatalf("closed refund campaign = %+v", closed)
	}
	assertWalletBalance(t, ctx, ledgerService, ownerID, models.CurrencyNGN, 0, wantRefund)
	assertWalletBalance(t, ctx, ledgerService, creatorID, models.CurrencyNGN, 0, awardAmount)
	if got := campaignReserveBalance(t, ctx, ledgerService, funded); got != 0 {
		t.Fatalf("reserve after refund = %d, want 0", got)
	}
	if got := countLedgerTransactionsForKey(t, pool, "campaign:refund:"+campaign.ID.String()); got != 1 {
		t.Fatalf("refund ledger transactions = %d, want 1", got)
	}

	again, err := service.CloseCampaign(ctx, ownerID.String(), campaign.ID.String())
	if err != nil {
		t.Fatalf("repeat CloseCampaign: %v", err)
	}
	if again.Status != models.CampaignStatusClosed || again.RefundedMinor != wantRefund {
		t.Fatalf("repeat close campaign = %+v", again)
	}
	assertWalletBalance(t, ctx, ledgerService, ownerID, models.CurrencyNGN, 0, wantRefund)
	if got := countLedgerTransactionsForKey(t, pool, "campaign:refund:"+campaign.ID.String()); got != 1 {
		t.Fatalf("refund ledger transactions after repeat = %d, want 1", got)
	}

	// An active campaign with a pending award cannot be closed.
	usOwnerID := createLedgerTestUserWithNationality(t, pool, "US")
	creditAvailableWallet(t, ctx, ledgerRepo, ledgerService, usOwnerID, models.CurrencyUSD, 10000)
	pendingCampaign, err := service.CreateCampaign(ctx, usOwnerID.String(), "Pending award", "", "USD", 10000)
	if err != nil {
		t.Fatalf("create USD campaign: %v", err)
	}
	fundedUSD, err := service.FundCampaign(ctx, usOwnerID.String(), pendingCampaign.ID.String())
	if err != nil {
		t.Fatalf("fund USD campaign: %v", err)
	}
	if fundedUSD.Currency != models.CurrencyUSD || fundedUSD.Status != models.CampaignStatusActive {
		t.Fatalf("funded USD campaign = %+v", fundedUSD)
	}
	if _, err := campaignRepo.ReserveCampaignAward(ctx, &models.CampaignAward{
		ID:            uuid.New(),
		CampaignID:    pendingCampaign.ID,
		CreatorUserID: creatorID,
		Currency:      models.CurrencyUSD,
		AmountMinor:   1000,
	}); err != nil {
		t.Fatalf("reserve pending award: %v", err)
	}
	if _, err := service.CloseCampaign(ctx, usOwnerID.String(), pendingCampaign.ID.String()); !errors.Is(err, ErrCampaignNotClosable) {
		t.Fatalf("close with pending award error = %v, want ErrCampaignNotClosable", err)
	}
}
