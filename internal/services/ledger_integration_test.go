package services

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"top1/internal/models"
	"top1/internal/repo"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

func ledgerTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()

	dsn := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping ledger integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect test database: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("ping test database: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func ledgerTestPGUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}

func createLedgerTestUser(t *testing.T, pool *pgxpool.Pool) uuid.UUID {
	t.Helper()
	return createLedgerTestUserWithNationality(t, pool, "NG")
}

func createLedgerTestUserWithNationality(
	t *testing.T,
	pool *pgxpool.Pool,
	nationality string,
) uuid.UUID {
	t.Helper()

	id := uuid.New()
	email := fmt.Sprintf("ledger-test-%s@example.com", id.String())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := pool.Exec(ctx, `
		INSERT INTO users (id, first_name, last_name, email, nationality, password_hash, active, verified)
		VALUES ($1, 'Ledger', 'Tester', $2, $3, 'not-a-real-hash', TRUE, TRUE)
	`, ledgerTestPGUUID(id), email, nationality)
	if err != nil {
		t.Fatalf("create test user: %v", err)
	}
	return id
}

func accountBalance(t *testing.T, pool *pgxpool.Pool, accountID uuid.UUID) int64 {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var balance int64
	if err := pool.QueryRow(
		ctx,
		`SELECT balance_minor FROM ledger_accounts WHERE id = $1`,
		ledgerTestPGUUID(accountID),
	).Scan(&balance); err != nil {
		t.Fatalf("read balance for account %s: %v", accountID, err)
	}
	return balance
}

type ledgerTestAccounts struct {
	userID    uuid.UUID
	pending   uuid.UUID
	available uuid.UUID
	clearing  uuid.UUID
}

func setupLedgerTestAccounts(
	t *testing.T,
	ctx context.Context,
	ledgerRepo *repo.LedgerRepository,
	ledgerService *LedgerService,
	pool *pgxpool.Pool,
) ledgerTestAccounts {
	t.Helper()

	userID := createLedgerTestUser(t, pool)
	if _, err := ledgerRepo.EnsureUserWallets(ctx, userID); err != nil {
		t.Fatalf("ensure user wallets: %v", err)
	}

	pendingBucket := models.WalletBucketPending
	pending, err := ledgerService.EnsureAccount(
		ctx,
		repo.UserWalletAccountKey(userID, models.CurrencyNGN, pendingBucket),
		models.LedgerAccountTypeUserWallet,
		models.CurrencyNGN,
		&userID,
		&pendingBucket,
	)
	if err != nil {
		t.Fatalf("ensure pending wallet account: %v", err)
	}

	availableBucket := models.WalletBucketAvailable
	available, err := ledgerService.EnsureAccount(
		ctx,
		repo.UserWalletAccountKey(userID, models.CurrencyNGN, availableBucket),
		models.LedgerAccountTypeUserWallet,
		models.CurrencyNGN,
		&userID,
		&availableBucket,
	)
	if err != nil {
		t.Fatalf("ensure available wallet account: %v", err)
	}

	clearing, err := ledgerService.EnsureAccount(
		ctx,
		repo.ProviderClearingAccountKey("flw", models.CurrencyNGN),
		models.LedgerAccountTypeProviderClearing,
		models.CurrencyNGN,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("ensure provider clearing account: %v", err)
	}

	return ledgerTestAccounts{
		userID:    userID,
		pending:   pending.ID,
		available: available.ID,
		clearing:  clearing.ID,
	}
}

func TestIntegrationSignupCreatesWalletsAndBackfillsExistingUsers(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()

	authRepo := repo.NewAuthRepository(pool)
	ledgerRepo := repo.NewLedgerRepository(pool)
	ledgerService := NewLedgerService(ledgerRepo)

	t.Run("signup creates one nationality-based wallet atomically", func(t *testing.T) {
		email := fmt.Sprintf("ledger-signup-%s@example.com", uuid.New().String())
		created, err := authRepo.CreateWithVerification(ctx, &models.User{
			FirstName:    "Ledger",
			LastName:     "Signup",
			Email:        email,
			Nationality:  "NG",
			PasswordHash: "not-a-real-hash",
		}, &models.EmailVerification{
			OTPHash:   "otp-hash",
			TokenHash: "token-hash",
			ExpiresAt: time.Now().Add(time.Hour),
		})
		if err != nil {
			t.Fatalf("CreateWithVerification: %v", err)
		}

		wallets, err := ledgerService.WalletSummaries(ctx, created.ID.String())
		if err != nil {
			t.Fatalf("WalletSummaries after signup: %v", err)
		}
		if len(wallets.Wallets) != 1 {
			t.Fatalf("signup wallets = %d, want 1", len(wallets.Wallets))
		}
		if wallets.Wallets[0].Currency != models.CurrencyNGN {
			t.Fatalf("signup wallet currency = %q, want NGN", wallets.Wallets[0].Currency)
		}
		for _, wallet := range wallets.Wallets {
			if wallet.PendingBalanceMinor != 0 ||
				wallet.AvailableBalanceMinor != 0 ||
				wallet.TotalBalanceMinor != 0 {
				t.Fatalf("new wallet %s has non-zero balance: %+v", wallet.Currency, wallet)
			}
		}

		assertWalletRows(t, pool, created.ID, 1)
		assertLedgerAccountRows(t, pool, created.ID, 2)

		// Calling the summary again must not duplicate anything.
		if _, err := ledgerService.WalletSummaries(ctx, created.ID.String()); err != nil {
			t.Fatalf("second WalletSummaries: %v", err)
		}
		assertWalletRows(t, pool, created.ID, 1)
		assertLedgerAccountRows(t, pool, created.ID, 2)
	})

	t.Run("existing user gets lazy backfill", func(t *testing.T) {
		existingID := createLedgerTestUser(t, pool)
		assertWalletRows(t, pool, existingID, 0)
		assertLedgerAccountRows(t, pool, existingID, 0)

		wallets, err := ledgerService.WalletSummaries(ctx, existingID.String())
		if err != nil {
			t.Fatalf("WalletSummaries for existing user: %v", err)
		}
		if len(wallets.Wallets) != 1 {
			t.Fatalf("backfilled wallets = %d, want 1", len(wallets.Wallets))
		}
		if wallets.Wallets[0].Currency != models.CurrencyNGN {
			t.Fatalf("backfilled wallet currency = %q, want NGN", wallets.Wallets[0].Currency)
		}
		assertWalletRows(t, pool, existingID, 1)
		assertLedgerAccountRows(t, pool, existingID, 2)
	})
}

func assertWalletRows(t *testing.T, pool *pgxpool.Pool, userID uuid.UUID, want int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var count int
	if err := pool.QueryRow(
		ctx,
		`SELECT count(*) FROM wallets WHERE user_id = $1`,
		ledgerTestPGUUID(userID),
	).Scan(&count); err != nil {
		t.Fatalf("count wallets: %v", err)
	}
	if count != want {
		t.Fatalf("wallet rows = %d, want %d", count, want)
	}
}

func assertLedgerAccountRows(t *testing.T, pool *pgxpool.Pool, userID uuid.UUID, want int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var count int
	if err := pool.QueryRow(
		ctx,
		`SELECT count(*) FROM ledger_accounts WHERE owner_user_id = $1`,
		ledgerTestPGUUID(userID),
	).Scan(&count); err != nil {
		t.Fatalf("count ledger accounts: %v", err)
	}
	if count != want {
		t.Fatalf("ledger account rows = %d, want %d", count, want)
	}
}

func TestIntegrationLedgerPostingIdempotencyImmutabilityAndReversal(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()

	ledgerRepo := repo.NewLedgerRepository(pool)
	ledgerService := NewLedgerService(ledgerRepo)
	accounts := setupLedgerTestAccounts(t, ctx, ledgerRepo, ledgerService, pool)
	clearingStart := accountBalance(t, pool, accounts.clearing)

	depositKey := "deposit:" + uuid.New().String()
	depositReq := PostingRequest{
		IdempotencyKey: depositKey,
		Description:    "Test deposit",
		Currency:       models.CurrencyNGN,
		Entries: []PostingEntry{
			{AccountID: accounts.clearing, Direction: models.LedgerDirectionDebit, AmountMinor: 100_000},
			{AccountID: accounts.pending, Direction: models.LedgerDirectionCredit, AmountMinor: 100_000},
		},
	}

	deposit, created, err := ledgerService.Post(ctx, depositReq)
	if err != nil {
		t.Fatalf("post deposit: %v", err)
	}
	if !created {
		t.Fatal("first deposit post should be created")
	}
	if len(deposit.Entries) != 2 {
		t.Fatalf("deposit entries = %d, want 2", len(deposit.Entries))
	}
	if got := accountBalance(t, pool, accounts.clearing); got != clearingStart+100_000 {
		t.Fatalf("clearing balance = %d, want %d", got, clearingStart+100_000)
	}
	if got := accountBalance(t, pool, accounts.pending); got != 100_000 {
		t.Fatalf("pending balance = %d, want 100000", got)
	}
	if got := accountBalance(t, pool, accounts.available); got != 0 {
		t.Fatalf("available balance = %d, want 0", got)
	}

	// Same key and same posting is idempotent.
	duplicate, created, err := ledgerService.Post(ctx, depositReq)
	if err != nil {
		t.Fatalf("duplicate deposit post: %v", err)
	}
	if created {
		t.Fatal("duplicate deposit post should not create a new transaction")
	}
	if duplicate.ID != deposit.ID {
		t.Fatalf("duplicate deposit ID = %s, want %s", duplicate.ID, deposit.ID)
	}
	if got := accountBalance(t, pool, accounts.pending); got != 100_000 {
		t.Fatalf("pending after duplicate = %d, want 100000", got)
	}

	// Same key with a different posting is a conflict and changes nothing.
	conflictingReq := depositReq
	conflictingReq.Entries = []PostingEntry{
		{AccountID: accounts.clearing, Direction: models.LedgerDirectionDebit, AmountMinor: 50_000},
		{AccountID: accounts.pending, Direction: models.LedgerDirectionCredit, AmountMinor: 50_000},
	}
	if _, _, err := ledgerService.Post(ctx, conflictingReq); !errors.Is(err, ErrLedgerIdempotencyConflict) {
		t.Fatalf("conflicting idempotency error = %v, want ErrLedgerIdempotencyConflict", err)
	}
	if got := accountBalance(t, pool, accounts.pending); got != 100_000 {
		t.Fatalf("pending after conflict = %d, want 100000", got)
	}

	// The database trigger rejects unbalanced postings even if the service is
	// bypassed, and rolls back the whole transaction.
	unbalancedKey := "unbalanced:" + uuid.New().String()
	_, _, err = ledgerRepo.PostTransaction(ctx, repo.PostTransactionParams{
		ID:             uuid.New(),
		IdempotencyKey: unbalancedKey,
		Description:    "Unbalanced direct post",
		Currency:       models.CurrencyNGN,
		Metadata:       []byte(`{}`),
		Entries: []repo.PostingEntryParams{
			{AccountID: accounts.clearing, Direction: models.LedgerDirectionDebit, AmountMinor: 50},
			{AccountID: accounts.pending, Direction: models.LedgerDirectionCredit, AmountMinor: 40},
		},
	})
	if err == nil {
		t.Fatal("unbalanced direct post unexpectedly succeeded")
	}
	var unbalancedCount int
	if err := pool.QueryRow(
		ctx,
		`SELECT count(*) FROM ledger_transactions WHERE idempotency_key = $1`,
		unbalancedKey,
	).Scan(&unbalancedCount); err != nil {
		t.Fatalf("count unbalanced transaction: %v", err)
	}
	if unbalancedCount != 0 {
		t.Fatalf("unbalanced transaction persisted %d times", unbalancedCount)
	}
	if got := accountBalance(t, pool, accounts.pending); got != 100_000 {
		t.Fatalf("pending after unbalanced rollback = %d, want 100000", got)
	}

	// Wallet transaction listing exposes user wallet entries, newest first, and
	// supports currency filtering.
	transactions, err := ledgerService.WalletTransactions(ctx, accounts.userID.String(), "ngn", 20, 0)
	if err != nil {
		t.Fatalf("WalletTransactions: %v", err)
	}
	if len(transactions.Transactions) != 1 {
		t.Fatalf("NGN wallet entries = %d, want 1", len(transactions.Transactions))
	}
	entry := transactions.Transactions[0]
	if entry.TransactionID != deposit.ID ||
		entry.WalletBucket != models.WalletBucketPending ||
		entry.Direction != models.LedgerDirectionCredit ||
		entry.AmountMinor != 100_000 {
		t.Fatalf("unexpected wallet entry: %+v", entry)
	}
	usdTransactions, err := ledgerService.WalletTransactions(ctx, accounts.userID.String(), "USD", 20, 0)
	if err != nil {
		t.Fatalf("WalletTransactions USD: %v", err)
	}
	if len(usdTransactions.Transactions) != 0 {
		t.Fatalf("USD wallet entries = %d, want 0", len(usdTransactions.Transactions))
	}
	if _, err := ledgerService.WalletTransactions(ctx, accounts.userID.String(), "US", 20, 0); !errors.Is(err, ErrLedgerInvalidCurrency) {
		t.Fatalf("invalid currency error = %v", err)
	}

	// Overdraft is rejected before any balance is changed.
	overdraft := PostingRequest{
		IdempotencyKey: "overdraft:" + uuid.New().String(),
		Description:    "Overdraft attempt",
		Currency:       models.CurrencyNGN,
		Entries: []PostingEntry{
			{AccountID: accounts.available, Direction: models.LedgerDirectionDebit, AmountMinor: 1},
			{AccountID: accounts.clearing, Direction: models.LedgerDirectionCredit, AmountMinor: 1},
		},
	}
	if _, _, err := ledgerService.Post(ctx, overdraft); !errors.Is(err, ErrLedgerInsufficientFunds) {
		t.Fatalf("overdraft error = %v, want ErrLedgerInsufficientFunds", err)
	}
	if got := accountBalance(t, pool, accounts.clearing); got != clearingStart+100_000 {
		t.Fatalf("clearing after overdraft = %d, want %d", got, clearingStart+100_000)
	}

	// A transaction in a different currency is rejected via account currency.
	usdClearing, err := ledgerService.EnsureAccount(
		ctx,
		repo.ProviderClearingAccountKey("flw", models.CurrencyUSD),
		models.LedgerAccountTypeProviderClearing,
		models.CurrencyUSD,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("ensure USD clearing account: %v", err)
	}
	currencyMismatch := PostingRequest{
		IdempotencyKey: "currency-mismatch:" + uuid.New().String(),
		Description:    "Mismatched currency",
		Currency:       models.CurrencyNGN,
		Entries: []PostingEntry{
			{AccountID: usdClearing.ID, Direction: models.LedgerDirectionDebit, AmountMinor: 100},
			{AccountID: accounts.pending, Direction: models.LedgerDirectionCredit, AmountMinor: 100},
		},
	}
	if _, _, err := ledgerService.Post(ctx, currencyMismatch); !errors.Is(err, ErrLedgerCurrencyMismatch) {
		t.Fatalf("currency mismatch error = %v, want ErrLedgerCurrencyMismatch", err)
	}

	// Ledger entries and transactions are immutable at the database level.
	if _, err := pool.Exec(
		ctx,
		`UPDATE ledger_entries SET amount_minor = amount_minor + 1 WHERE transaction_id = $1`,
		ledgerTestPGUUID(deposit.ID),
	); err == nil {
		t.Fatal("ledger entry update unexpectedly succeeded")
	}
	if _, err := pool.Exec(
		ctx,
		`DELETE FROM ledger_transactions WHERE id = $1`,
		ledgerTestPGUUID(deposit.ID),
	); err == nil {
		t.Fatal("ledger transaction delete unexpectedly succeeded")
	}
	if _, err := pool.Exec(
		ctx,
		`UPDATE ledger_accounts SET currency = 'USD' WHERE id = $1`,
		ledgerTestPGUUID(accounts.pending),
	); err == nil {
		t.Fatal("ledger account identity update unexpectedly succeeded")
	}

	// Reversal posts a new, opposite transaction and is idempotent.
	reversal, err := ledgerService.Reverse(ctx, deposit.ID, "", "")
	if err != nil {
		t.Fatalf("Reverse deposit: %v", err)
	}
	if reversal.ID == deposit.ID {
		t.Fatal("reversal reused the original transaction ID")
	}
	if reversal.ReversesTransactionID == nil || *reversal.ReversesTransactionID != deposit.ID {
		t.Fatalf("reversal does not point to deposit: %+v", reversal.ReversesTransactionID)
	}
	if got := accountBalance(t, pool, accounts.clearing); got != clearingStart {
		t.Fatalf("clearing after reversal = %d, want %d", got, clearingStart)
	}
	if got := accountBalance(t, pool, accounts.pending); got != 0 {
		t.Fatalf("pending after reversal = %d, want 0", got)
	}

	repeated, err := ledgerService.Reverse(ctx, deposit.ID, "", "")
	if err != nil {
		t.Fatalf("repeat Reverse deposit: %v", err)
	}
	if repeated.ID != reversal.ID {
		t.Fatalf("repeated reversal ID = %s, want %s", repeated.ID, reversal.ID)
	}
	if _, err := ledgerService.Reverse(ctx, reversal.ID, "", ""); !errors.Is(err, ErrLedgerInvalidReversal) {
		t.Fatalf("reversing a reversal error = %v, want ErrLedgerInvalidReversal", err)
	}
}

func TestIntegrationLedgerConcurrentPostings(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()

	ledgerRepo := repo.NewLedgerRepository(pool)
	ledgerService := NewLedgerService(ledgerRepo)

	fundAvailable := func(t *testing.T, accounts ledgerTestAccounts, amount int64) {
		t.Helper()
		if _, _, err := ledgerService.Post(ctx, PostingRequest{
			IdempotencyKey: "deposit:" + uuid.New().String(),
			Description:    "Concurrent test deposit",
			Currency:       models.CurrencyNGN,
			Entries: []PostingEntry{
				{AccountID: accounts.clearing, Direction: models.LedgerDirectionDebit, AmountMinor: amount},
				{AccountID: accounts.pending, Direction: models.LedgerDirectionCredit, AmountMinor: amount},
			},
		}); err != nil {
			t.Fatalf("fund deposit: %v", err)
		}

		if _, _, err := ledgerService.Post(ctx, PostingRequest{
			IdempotencyKey: "settle:" + uuid.New().String(),
			Description:    "Concurrent test settlement",
			Currency:       models.CurrencyNGN,
			Entries: []PostingEntry{
				{AccountID: accounts.pending, Direction: models.LedgerDirectionDebit, AmountMinor: amount},
				{AccountID: accounts.available, Direction: models.LedgerDirectionCredit, AmountMinor: amount},
			},
		}); err != nil {
			t.Fatalf("settle deposit: %v", err)
		}
	}

	t.Run("concurrent debits never overdraw the wallet", func(t *testing.T) {
		accounts := setupLedgerTestAccounts(t, ctx, ledgerRepo, ledgerService, pool)
		clearingStart := accountBalance(t, pool, accounts.clearing)
		fundAvailable(t, accounts, 100_000)

		const workers = 8
		const withdrawal = int64(20_000)

		errs := make([]error, workers)
		var wg sync.WaitGroup
		start := make(chan struct{})

		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func(index int) {
				defer wg.Done()
				<-start
				_, _, errs[index] = ledgerService.Post(ctx, PostingRequest{
					IdempotencyKey: fmt.Sprintf("withdraw:%s:%d", accounts.userID.String(), index),
					Description:    "Concurrent withdrawal",
					Currency:       models.CurrencyNGN,
					Entries: []PostingEntry{
						{AccountID: accounts.available, Direction: models.LedgerDirectionDebit, AmountMinor: withdrawal},
						{AccountID: accounts.clearing, Direction: models.LedgerDirectionCredit, AmountMinor: withdrawal},
					},
				})
			}(i)
		}
		close(start)
		wg.Wait()

		succeeded := 0
		insufficient := 0
		for _, err := range errs {
			switch {
			case err == nil:
				succeeded++
			case errors.Is(err, ErrLedgerInsufficientFunds):
				insufficient++
			default:
				t.Fatalf("unexpected concurrent posting error: %v", err)
			}
		}

		if succeeded != 5 || insufficient != 3 {
			t.Fatalf("concurrent withdrawals: %d succeeded, %d insufficient; want 5 and 3", succeeded, insufficient)
		}
		if got := accountBalance(t, pool, accounts.available); got != 0 {
			t.Fatalf("available after concurrent withdrawals = %d, want 0", got)
		}
		if got := accountBalance(t, pool, accounts.clearing); got != clearingStart {
			t.Fatalf("clearing after concurrent withdrawals = %d, want %d", got, clearingStart)
		}
	})

	t.Run("concurrent duplicate idempotency key posts once", func(t *testing.T) {
		accounts := setupLedgerTestAccounts(t, ctx, ledgerRepo, ledgerService, pool)
		clearingStart := accountBalance(t, pool, accounts.clearing)
		fundAvailable(t, accounts, 50_000)

		const workers = 8
		const amount = int64(10_000)
		key := "withdraw-duplicate:" + uuid.New().String()

		type result struct {
			transaction *models.LedgerTransaction
			created     bool
			err         error
		}
		results := make([]result, workers)
		var wg sync.WaitGroup
		start := make(chan struct{})

		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func(index int) {
				defer wg.Done()
				<-start
				tx, created, err := ledgerService.Post(ctx, PostingRequest{
					IdempotencyKey: key,
					Description:    "Duplicate withdrawal",
					Currency:       models.CurrencyNGN,
					Entries: []PostingEntry{
						{AccountID: accounts.available, Direction: models.LedgerDirectionDebit, AmountMinor: amount},
						{AccountID: accounts.clearing, Direction: models.LedgerDirectionCredit, AmountMinor: amount},
					},
				})
				results[index] = result{transaction: tx, created: created, err: err}
			}(i)
		}
		close(start)
		wg.Wait()

		createdCount := 0
		transactionIDs := map[uuid.UUID]struct{}{}
		for _, res := range results {
			if res.err != nil {
				t.Fatalf("concurrent duplicate posting error: %v", res.err)
			}
			if res.transaction == nil {
				t.Fatal("concurrent duplicate posting returned nil transaction")
			}
			if res.created {
				createdCount++
			}
			transactionIDs[res.transaction.ID] = struct{}{}
		}

		if createdCount != 1 {
			t.Fatalf("created count = %d, want 1", createdCount)
		}
		if len(transactionIDs) != 1 {
			t.Fatalf("distinct transaction IDs = %d, want 1", len(transactionIDs))
		}
		if got := accountBalance(t, pool, accounts.available); got != 40_000 {
			t.Fatalf("available after duplicate key = %d, want 40000", got)
		}
		if got := accountBalance(t, pool, accounts.clearing); got != clearingStart+40_000 {
			t.Fatalf("clearing after duplicate key = %d, want %d", got, clearingStart+40_000)
		}
	})
}
