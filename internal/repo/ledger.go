package repo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"uuid"

	"top1/internal/db/sqlc"
	"top1/internal/models"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrLedgerInvalidAccount      = errors.New("invalid ledger account")
	ErrLedgerInvalidPosting      = errors.New("invalid ledger posting")
	ErrLedgerInvalidCurrency     = errors.New("invalid currency")
	ErrLedgerAccountNotFound     = errors.New("ledger account not found")
	ErrLedgerAccountMismatch     = errors.New("ledger account exists with different attributes")
	ErrLedgerTransactionNotFound = errors.New("ledger transaction not found")
	ErrLedgerIdempotencyConflict = errors.New("idempotency key was already used for a different posting")
	ErrLedgerCurrencyMismatch    = errors.New("ledger account currency does not match transaction currency")
	ErrLedgerInsufficientFunds   = errors.New("ledger posting would make an account balance negative")
	ErrLedgerAlreadyReversed     = errors.New("ledger transaction has already been reversed")
	ErrLedgerInvalidReversal     = errors.New("ledger transaction cannot be reversed")
	ErrLedgerWalletNotFound      = errors.New("ledger wallet not found")
)

// UserWalletAccountKey is the deterministic account key for one bucket of a
// user's currency wallet.
func UserWalletAccountKey(userID uuid.UUID, currency, bucket string) string {
	return fmt.Sprintf("user_wallet:%s:%s:%s", userID.String(), currency, bucket)
}

// ProviderClearingAccountKey is the deterministic account key for a payment
// provider's clearing (asset) account in one currency.
func ProviderClearingAccountKey(provider, currency string) string {
	return fmt.Sprintf("provider_clearing:%s:%s", provider, currency)
}

// CampaignReserveAccountKey is the deterministic escrow account key for one
// campaign budget in one currency.
func CampaignReserveAccountKey(campaignID uuid.UUID, currency string) string {
	return fmt.Sprintf("campaign_reserve:%s:%s", campaignID.String(), currency)
}

// PayoutPendingAccountKey is the deterministic payout clearing liability key
// for one provider/currency.
func PayoutPendingAccountKey(provider, currency string) string {
	return fmt.Sprintf("payout_pending:%s:%s", provider, currency)
}

// ProviderFeeExpenseAccountKey is the deterministic provider fee expense key
// for one provider/currency.
func ProviderFeeExpenseAccountKey(provider, currency string) string {
	return fmt.Sprintf("provider_fee_expense:%s:%s", provider, currency)
}

type LedgerRepository struct {
	pool    *pgxpool.Pool
	queries *sqlc.Queries
}

func NewLedgerRepository(pool *pgxpool.Pool) *LedgerRepository {
	return &LedgerRepository{
		pool:    pool,
		queries: sqlc.New(pool),
	}
}

type EnsureLedgerAccountParams struct {
	AccountKey   string
	AccountType  string
	Currency     string
	NormalSide   string
	OwnerUserID  *uuid.UUID
	WalletBucket *string
}

// EnsureAccount creates an account if missing and returns the existing one
// otherwise. If an account with the same key exists with different immutable
// attributes, it returns ErrLedgerAccountMismatch.
func (r *LedgerRepository) EnsureAccount(
	ctx context.Context,
	params EnsureLedgerAccountParams,
) (*models.LedgerAccount, error) {
	return ensureLedgerAccount(ctx, r.queries, params)
}

func ensureLedgerAccount(
	ctx context.Context,
	q *sqlc.Queries,
	params EnsureLedgerAccountParams,
) (*models.LedgerAccount, error) {
	var owner pgtype.UUID
	if params.OwnerUserID != nil {
		owner = toPGUUID(*params.OwnerUserID)
	}

	row, err := q.EnsureLedgerAccount(ctx, sqlc.EnsureLedgerAccountParams{
		AccountKey:   params.AccountKey,
		AccountType:  params.AccountType,
		Currency:     params.Currency,
		NormalSide:   params.NormalSide,
		OwnerUserID:  owner,
		WalletBucket: params.WalletBucket,
	})
	if err != nil {
		return nil, err
	}

	account := mapLedgerAccount(row)

	if account.AccountKey != params.AccountKey ||
		account.AccountType != params.AccountType ||
		account.Currency != params.Currency ||
		account.NormalSide != params.NormalSide ||
		!uuidPtrEqual(account.OwnerUserID, params.OwnerUserID) ||
		!stringPtrEqual(account.WalletBucket, params.WalletBucket) {
		return nil, fmt.Errorf("%w: %s", ErrLedgerAccountMismatch, params.AccountKey)
	}

	return &account, nil
}

// EnsureUserWallets lazily creates and returns the user's single wallet in
// their nationality-based base currency. Legacy multi-currency wallet rows are
// no longer created.
func (r *LedgerRepository) EnsureUserWallets(
	ctx context.Context,
	userID uuid.UUID,
) ([]models.WalletSummary, error) {
	pgUserID := toPGUUID(userID)

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	q := r.queries.WithTx(tx)

	existing, err := q.ListWalletSummariesByUserID(ctx, pgUserID)
	if err != nil {
		return nil, err
	}
	if len(existing) == 0 {
		var nationality string
		if err := tx.QueryRow(
			ctx,
			`SELECT nationality FROM users WHERE id = $1`,
			pgUserID,
		).Scan(&nationality); err != nil {
			return nil, err
		}
		if err := ensureUserWalletTx(
			ctx,
			q,
			userID,
			models.BaseCurrencyForNationality(nationality),
		); err != nil {
			return nil, err
		}
		existing, err = q.ListWalletSummariesByUserID(ctx, pgUserID)
		if err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	return mapWalletSummaries(existing), nil
}

// ensureUserWalletTx is used inside the signup transaction and lazy wallet
// provisioning to create the single policy wallet for a user.
func ensureUserWalletTx(
	ctx context.Context,
	q *sqlc.Queries,
	userID uuid.UUID,
	currency string,
) error {
	pgUserID := toPGUUID(userID)

	pendingBucket := models.WalletBucketPending
	pending, err := ensureLedgerAccount(ctx, q, EnsureLedgerAccountParams{
		AccountKey:   UserWalletAccountKey(userID, currency, pendingBucket),
		AccountType:  models.LedgerAccountTypeUserWallet,
		Currency:     currency,
		NormalSide:   models.LedgerNormalSideCredit,
		OwnerUserID:  &userID,
		WalletBucket: &pendingBucket,
	})
	if err != nil {
		return err
	}

	availableBucket := models.WalletBucketAvailable
	available, err := ensureLedgerAccount(ctx, q, EnsureLedgerAccountParams{
		AccountKey:   UserWalletAccountKey(userID, currency, availableBucket),
		AccountType:  models.LedgerAccountTypeUserWallet,
		Currency:     currency,
		NormalSide:   models.LedgerNormalSideCredit,
		OwnerUserID:  &userID,
		WalletBucket: &availableBucket,
	})
	if err != nil {
		return err
	}

	pendingID := toPGUUID(pending.ID)
	availableID := toPGUUID(available.ID)

	walletRow, err := q.EnsureWallet(ctx, sqlc.EnsureWalletParams{
		UserID:             pgUserID,
		Currency:           currency,
		PendingAccountID:   pendingID,
		AvailableAccountID: availableID,
	})
	if err != nil {
		return err
	}

	if walletRow.PendingAccountID != pendingID ||
		walletRow.AvailableAccountID != availableID {
		return fmt.Errorf("%w: wallet %s %s points at different ledger accounts", ErrLedgerAccountMismatch, userID.String(), currency)
	}

	return nil
}

// GetWalletAccountIDs returns the pending and available ledger account IDs of
// an existing wallet for one user and currency.
func (r *LedgerRepository) GetWalletAccountIDs(
	ctx context.Context,
	userID uuid.UUID,
	currency string,
) (uuid.UUID, uuid.UUID, error) {
	row, err := r.queries.GetWalletByUserIDAndCurrency(
		ctx,
		sqlc.GetWalletByUserIDAndCurrencyParams{
			UserID:   toPGUUID(userID),
			Currency: currency,
		},
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil(), uuid.Nil(), ErrLedgerWalletNotFound
		}
		return uuid.Nil(), uuid.Nil(), err
	}

	return uuid.UUID(row.PendingAccountID.Bytes),
		uuid.UUID(row.AvailableAccountID.Bytes),
		nil
}

// ListWalletEntries returns ledger lines affecting the user's wallet accounts,
// newest first. An empty currency returns all currencies.
func (r *LedgerRepository) ListWalletEntries(
	ctx context.Context,
	userID uuid.UUID,
	currency string,
	limit int,
	offset int,
) ([]models.WalletEntry, error) {
	pgUserID := toPGUUID(userID)
	pgLimit := int32(limit)
	pgOffset := int32(offset)

	if currency == "" {
		rows, err := r.queries.ListWalletEntriesByUserID(ctx, sqlc.ListWalletEntriesByUserIDParams{
			OwnerUserID: pgUserID,
			Limit:       pgLimit,
			Offset:      pgOffset,
		})
		if err != nil {
			return nil, err
		}

		entries := make([]models.WalletEntry, 0, len(rows))
		for _, row := range rows {
			entries = append(entries, mapWalletEntryRow(
				row.ID,
				row.TransactionID,
				row.Description,
				row.Currency,
				row.WalletBucket,
				row.Direction,
				row.AmountMinor,
				row.CreatedAt,
				row.IdempotencyKey,
				row.Metadata,
				row.Status,
				row.SettlementTransactionID,
				row.SettledAt,
			))
		}
		return entries, nil
	}

	rows, err := r.queries.ListWalletEntriesByUserIDAndCurrency(
		ctx,
		sqlc.ListWalletEntriesByUserIDAndCurrencyParams{
			OwnerUserID: pgUserID,
			Currency:    currency,
			Limit:       pgLimit,
			Offset:      pgOffset,
		},
	)
	if err != nil {
		return nil, err
	}

	entries := make([]models.WalletEntry, 0, len(rows))
	for _, row := range rows {
		entries = append(entries, mapWalletEntryRow(
			row.ID,
			row.TransactionID,
			row.Description,
			row.Currency,
			row.WalletBucket,
			row.Direction,
			row.AmountMinor,
			row.CreatedAt,
			row.IdempotencyKey,
			row.Metadata,
			row.Status,
			row.SettlementTransactionID,
			row.SettledAt,
		))
	}
	return entries, nil
}

type PostingEntryParams struct {
	AccountID   uuid.UUID
	Direction   string
	AmountMinor int64
}

type PostTransactionParams struct {
	ID                    uuid.UUID
	IdempotencyKey        string
	Description           string
	Currency              string
	Metadata              []byte
	ReversesTransactionID *uuid.UUID
	Entries               []PostingEntryParams
}

type lockedAccountBalance struct {
	account   sqlc.LedgerAccount
	delta     int64
	newAmount int64
}

// PostTransaction writes one balanced ledger transaction atomically. Posting
// with an existing idempotency_key returns the existing transaction when the
// request matches, or ErrLedgerIdempotencyConflict when it does not.
func (r *LedgerRepository) PostTransaction(
	ctx context.Context,
	params PostTransactionParams,
) (*models.LedgerTransaction, bool, error) {
	if len(params.Entries) < 2 {
		return nil, false, ErrLedgerInvalidPosting
	}
	if params.Metadata == nil {
		params.Metadata = []byte("{}")
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback(ctx)

	q := r.queries.WithTx(tx)

	var reverses pgtype.UUID
	if params.ReversesTransactionID != nil {
		reverses = toPGUUID(*params.ReversesTransactionID)
	}

	inserted, err := q.InsertLedgerTransaction(ctx, sqlc.InsertLedgerTransactionParams{
		ID:                    toPGUUID(params.ID),
		IdempotencyKey:        params.IdempotencyKey,
		Description:           params.Description,
		Currency:              params.Currency,
		Metadata:              params.Metadata,
		ReversesTransactionID: reverses,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return r.resolveIdempotentPosting(ctx, q, params)
		}
		if isLedgerReverseUniqueViolation(err) {
			return nil, false, ErrLedgerAlreadyReversed
		}
		return nil, false, err
	}

	deltas, accountOrder, err := postingDeltas(params.Entries)
	if err != nil {
		return nil, false, err
	}

	locked := make([]lockedAccountBalance, 0, len(accountOrder))
	entries := make([]models.LedgerEntry, 0, len(params.Entries))
	entryIDs := make([]uuid.UUID, len(params.Entries))

	for _, accountID := range accountOrder {
		row, err := q.LockLedgerAccountByID(ctx, toPGUUID(accountID))
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, false, fmt.Errorf("%w: %s", ErrLedgerAccountNotFound, accountID.String())
			}
			return nil, false, err
		}

		if row.Currency != params.Currency {
			return nil, false, fmt.Errorf("%w: account %s is %s, transaction is %s",
				ErrLedgerCurrencyMismatch, row.AccountKey, row.Currency, params.Currency)
		}

		delta, err := signedBalanceDelta(row.NormalSide, deltas[accountID])
		if err != nil {
			return nil, false, fmt.Errorf("%w: unsupported normal side on %s", ErrLedgerInvalidPosting, row.AccountKey)
		}
		newAmount, err := checkedAddInt64(row.BalanceMinor, delta)
		if err != nil {
			return nil, false, fmt.Errorf("%w: balance overflow on %s", ErrLedgerInvalidPosting, row.AccountKey)
		}
		if newAmount < 0 {
			return nil, false, fmt.Errorf("%w: account %s", ErrLedgerInsufficientFunds, row.AccountKey)
		}

		locked = append(locked, lockedAccountBalance{
			account:   row,
			delta:     delta,
			newAmount: newAmount,
		})
	}

	for i, entry := range params.Entries {
		entryID := uuid.New()
		entryIDs[i] = entryID

		if err := q.InsertLedgerEntry(ctx, sqlc.InsertLedgerEntryParams{
			ID:            toPGUUID(entryID),
			TransactionID: inserted.ID,
			AccountID:     toPGUUID(entry.AccountID),
			Currency:      params.Currency,
			Direction:     entry.Direction,
			AmountMinor:   entry.AmountMinor,
		}); err != nil {
			return nil, false, err
		}

		entries = append(entries, models.LedgerEntry{
			ID:            entryID,
			TransactionID: uuid.UUID(inserted.ID.Bytes),
			AccountID:     entry.AccountID,
			Currency:      params.Currency,
			Direction:     entry.Direction,
			AmountMinor:   entry.AmountMinor,
			CreatedAt:     inserted.CreatedAt.Time,
		})
	}

	for _, item := range locked {
		if item.delta == 0 {
			continue
		}
		if _, err := q.UpdateLedgerAccountBalance(ctx, sqlc.UpdateLedgerAccountBalanceParams{
			ID:           item.account.ID,
			BalanceMinor: item.delta,
		}); err != nil {
			return nil, false, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, false, err
	}

	transaction := mapLedgerTransaction(inserted, entries)
	return &transaction, true, nil
}

func (r *LedgerRepository) resolveIdempotentPosting(
	ctx context.Context,
	q *sqlc.Queries,
	params PostTransactionParams,
) (*models.LedgerTransaction, bool, error) {
	row, err := q.GetLedgerTransactionByIdempotencyKey(ctx, params.IdempotencyKey)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, false, fmt.Errorf("%w: %s", ErrLedgerIdempotencyConflict, params.IdempotencyKey)
		}
		return nil, false, err
	}

	entryRows, err := q.ListLedgerEntriesByTransactionID(ctx, row.ID)
	if err != nil {
		return nil, false, err
	}

	existingEntries := make([]models.LedgerEntry, 0, len(entryRows))
	for _, entryRow := range entryRows {
		existingEntries = append(existingEntries, mapLedgerEntry(entryRow))
	}

	existing := mapLedgerTransaction(row, existingEntries)

	if existing.Currency != params.Currency ||
		!uuidPtrEqual(existing.ReversesTransactionID, params.ReversesTransactionID) ||
		!samePostingEntries(existing.Entries, params.Entries) {
		return nil, false, fmt.Errorf("%w: %s", ErrLedgerIdempotencyConflict, params.IdempotencyKey)
	}

	return &existing, false, nil
}

// GetTransactionWithEntries loads a transaction and its entries.
func (r *LedgerRepository) GetTransactionWithEntries(
	ctx context.Context,
	transactionID uuid.UUID,
) (*models.LedgerTransaction, error) {
	row, err := r.queries.GetLedgerTransactionByID(ctx, toPGUUID(transactionID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrLedgerTransactionNotFound
		}
		return nil, err
	}

	entries, err := r.entriesForTransaction(ctx, r.queries, row.ID)
	if err != nil {
		return nil, err
	}

	transaction := mapLedgerTransaction(row, entries)
	return &transaction, nil
}

// GetTransactionByReversesID loads the reversal transaction for an original
// transaction, if one exists.
func (r *LedgerRepository) GetTransactionByReversesID(
	ctx context.Context,
	originalID uuid.UUID,
) (*models.LedgerTransaction, error) {
	row, err := r.queries.GetLedgerTransactionByReversesID(ctx, toPGUUID(originalID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrLedgerTransactionNotFound
		}
		return nil, err
	}

	entries, err := r.entriesForTransaction(ctx, r.queries, row.ID)
	if err != nil {
		return nil, err
	}

	transaction := mapLedgerTransaction(row, entries)
	return &transaction, nil
}

// GetTransactionByIdempotencyKey loads a ledger transaction and its entries by
// idempotency key.
func (r *LedgerRepository) GetTransactionByIdempotencyKey(
	ctx context.Context,
	idempotencyKey string,
) (*models.LedgerTransaction, error) {
	row, err := r.queries.GetLedgerTransactionByIdempotencyKey(ctx, idempotencyKey)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrLedgerTransactionNotFound
		}
		return nil, err
	}
	entries, err := r.entriesForTransaction(ctx, r.queries, row.ID)
	if err != nil {
		return nil, err
	}
	transaction := mapLedgerTransaction(row, entries)
	return &transaction, nil
}

func (r *LedgerRepository) entriesForTransaction(
	ctx context.Context,
	q *sqlc.Queries,
	transactionID pgtype.UUID,
) ([]models.LedgerEntry, error) {
	rows, err := q.ListLedgerEntriesByTransactionID(ctx, transactionID)
	if err != nil {
		return nil, err
	}

	entries := make([]models.LedgerEntry, 0, len(rows))
	for _, row := range rows {
		entries = append(entries, mapLedgerEntry(row))
	}
	return entries, nil
}

func postingDeltas(entries []PostingEntryParams) (map[uuid.UUID]int64, []uuid.UUID, error) {
	// Accumulate credit-minus-debit per account. The sign is applied once the
	// account is locked and its normal_side is known.
	type totals struct {
		debit  int64
		credit int64
	}
	byAccount := make(map[uuid.UUID]*totals, len(entries))
	order := make([]uuid.UUID, 0, len(entries))

	for _, entry := range entries {
		if entry.AccountID == uuid.Nil() || entry.AmountMinor <= 0 {
			return nil, nil, ErrLedgerInvalidPosting
		}
		if entry.Direction != models.LedgerDirectionDebit &&
			entry.Direction != models.LedgerDirectionCredit {
			return nil, nil, ErrLedgerInvalidPosting
		}

		t, ok := byAccount[entry.AccountID]
		if !ok {
			t = &totals{}
			byAccount[entry.AccountID] = t
			order = append(order, entry.AccountID)
		}

		var err error
		if entry.Direction == models.LedgerDirectionDebit {
			t.debit, err = checkedAddInt64(t.debit, entry.AmountMinor)
		} else {
			t.credit, err = checkedAddInt64(t.credit, entry.AmountMinor)
		}
		if err != nil {
			return nil, nil, fmt.Errorf("%w: amount overflow", ErrLedgerInvalidPosting)
		}
	}

	sort.Slice(order, func(i, j int) bool {
		return bytes.Compare(order[i][:], order[j][:]) < 0
	})

	deltas := make(map[uuid.UUID]int64, len(byAccount))
	for id, t := range byAccount {
		netCreditMinusDebit, err := checkedAddInt64(t.credit, -t.debit)
		if err != nil {
			return nil, nil, fmt.Errorf("%w: amount overflow", ErrLedgerInvalidPosting)
		}
		deltas[id] = netCreditMinusDebit
	}

	return deltas, order, nil
}

func signedBalanceDelta(normalSide string, creditMinusDebit int64) (int64, error) {
	switch normalSide {
	case models.LedgerNormalSideCredit:
		return creditMinusDebit, nil
	case models.LedgerNormalSideDebit:
		if creditMinusDebit == math.MinInt64 {
			return 0, ErrLedgerInvalidPosting
		}
		return -creditMinusDebit, nil
	default:
		return 0, ErrLedgerInvalidPosting
	}
}

func samePostingEntries(
	existing []models.LedgerEntry,
	requested []PostingEntryParams,
) bool {
	if len(existing) != len(requested) {
		return false
	}

	left := make([]PostingEntryParams, 0, len(existing))
	for _, entry := range existing {
		left = append(left, PostingEntryParams{
			AccountID:   entry.AccountID,
			Direction:   entry.Direction,
			AmountMinor: entry.AmountMinor,
		})
	}
	right := append([]PostingEntryParams(nil), requested...)

	sortPostingEntries(left)
	sortPostingEntries(right)

	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func sortPostingEntries(entries []PostingEntryParams) {
	sort.Slice(entries, func(i, j int) bool {
		if cmp := bytes.Compare(entries[i].AccountID[:], entries[j].AccountID[:]); cmp != 0 {
			return cmp < 0
		}
		if entries[i].Direction != entries[j].Direction {
			return entries[i].Direction < entries[j].Direction
		}
		return entries[i].AmountMinor < entries[j].AmountMinor
	})
}

func checkedAddInt64(a, b int64) (int64, error) {
	if b > 0 && a > math.MaxInt64-b {
		return 0, ErrLedgerInvalidPosting
	}
	if b < 0 && a < math.MinInt64-b {
		return 0, ErrLedgerInvalidPosting
	}
	return a + b, nil
}

func isLedgerReverseUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		return false
	}
	return pgErr.ConstraintName == "ledger_transactions_reverses_transaction_id_key"
}

func mapLedgerAccount(row sqlc.LedgerAccount) models.LedgerAccount {
	return models.LedgerAccount{
		ID:           uuid.UUID(row.ID.Bytes),
		AccountKey:   row.AccountKey,
		AccountType:  row.AccountType,
		Currency:     row.Currency,
		NormalSide:   row.NormalSide,
		OwnerUserID:  nullableUUID(row.OwnerUserID),
		WalletBucket: row.WalletBucket,
		BalanceMinor: row.BalanceMinor,
		CreatedAt:    row.CreatedAt.Time,
		UpdatedAt:    row.UpdatedAt.Time,
	}
}

func mapLedgerEntry(row sqlc.LedgerEntry) models.LedgerEntry {
	return models.LedgerEntry{
		ID:            uuid.UUID(row.ID.Bytes),
		TransactionID: uuid.UUID(row.TransactionID.Bytes),
		AccountID:     uuid.UUID(row.AccountID.Bytes),
		Currency:      row.Currency,
		Direction:     row.Direction,
		AmountMinor:   row.AmountMinor,
		CreatedAt:     row.CreatedAt.Time,
	}
}

func mapLedgerTransaction(
	row sqlc.LedgerTransaction,
	entries []models.LedgerEntry,
) models.LedgerTransaction {
	metadata := row.Metadata
	if len(metadata) == 0 {
		metadata = []byte("{}")
	} else {
		metadata = append(json.RawMessage(nil), metadata...)
	}

	if entries == nil {
		entries = []models.LedgerEntry{}
	}

	return models.LedgerTransaction{
		ID:                    uuid.UUID(row.ID.Bytes),
		IdempotencyKey:        row.IdempotencyKey,
		Description:           row.Description,
		Currency:              row.Currency,
		Metadata:              json.RawMessage(metadata),
		ReversesTransactionID: nullableUUID(row.ReversesTransactionID),
		CreatedAt:             row.CreatedAt.Time,
		Entries:               entries,
	}
}

func mapWalletSummaries(rows []sqlc.ListWalletSummariesByUserIDRow) []models.WalletSummary {
	wallets := make([]models.WalletSummary, 0, len(rows))
	for _, row := range rows {
		pending := row.PendingBalanceMinor
		available := row.AvailableBalanceMinor
		wallets = append(wallets, models.WalletSummary{
			ID:                    uuid.UUID(row.ID.Bytes),
			Currency:              row.Currency,
			PendingBalanceMinor:   pending,
			AvailableBalanceMinor: available,
			TotalBalanceMinor:     pending + available,
			CreatedAt:             row.CreatedAt.Time,
			UpdatedAt:             row.UpdatedAt.Time,
		})
	}
	return wallets
}

func mapWalletEntryRow(
	id pgtype.UUID,
	transactionID pgtype.UUID,
	description string,
	currency string,
	walletBucket string,
	direction string,
	amountMinor int64,
	createdAt pgtype.Timestamptz,
	idempotencyKey string,
	metadataRaw []byte,
	status string,
	settlementTransactionID pgtype.UUID,
	settledAt pgtype.Timestamptz,
) models.WalletEntry {
	metadata := parseWalletMetadata(metadataRaw)
	entryType := walletMetadataString(metadata, "source")
	if entryType == "" {
		entryType = walletEntryTypeFromKey(idempotencyKey)
	}
	paymentMethod := walletMetadataString(metadata, "payment_method", "payment_type")
	provider := walletMetadataString(metadata, "provider")
	providerTxID := walletMetadataString(metadata, "provider_transaction_id")
	providerRef := walletMetadataString(metadata, "provider_reference")
	txRef := walletMetadataString(metadata, "tx_ref")
	reference := firstNonEmptyString(
		txRef,
		providerRef,
		providerTxID,
		walletMetadataString(metadata, "campaign_id"),
		walletMetadataString(metadata, "award_id"),
		walletMetadataString(metadata, "payout_id"),
		walletMetadataString(metadata, "deposit_id"),
		walletMetadataString(metadata, "intent_id"),
	)
	return models.WalletEntry{
		ID:                      uuid.UUID(id.Bytes),
		TransactionID:           uuid.UUID(transactionID.Bytes),
		Description:             description,
		Currency:                currency,
		WalletBucket:            walletBucket,
		Direction:               direction,
		AmountMinor:             amountMinor,
		Status:                  status,
		Type:                    entryType,
		PaymentMethod:           paymentMethod,
		Provider:                provider,
		ProviderTransactionID:   providerTxID,
		ProviderReference:       providerRef,
		TxRef:                   txRef,
		Reference:               reference,
		SettlementTransactionID: nullableUUID(settlementTransactionID),
		SettledAt:               nullableTime(settledAt),
		CreatedAt:               createdAt.Time,
	}
}

func parseWalletMetadata(raw []byte) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var metadata map[string]any
	if err := json.Unmarshal(raw, &metadata); err != nil {
		return nil
	}
	return metadata
}

func walletMetadataString(metadata map[string]any, keys ...string) string {
	for _, key := range keys {
		value, ok := metadata[key]
		if !ok || value == nil {
			continue
		}
		if text, ok := value.(string); ok {
			if trimmed := strings.TrimSpace(text); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

func walletEntryTypeFromKey(idempotencyKey string) string {
	switch {
	case strings.HasPrefix(idempotencyKey, "flutterwave:charge:intent:"):
		return "wallet_topup"
	case strings.HasPrefix(idempotencyKey, "flutterwave:virtual_account_deposit:"):
		return "virtual_account_deposit"
	case strings.HasPrefix(idempotencyKey, "flutterwave:settle:intent:"):
		return "wallet_topup_settlement"
	case strings.HasPrefix(idempotencyKey, "flutterwave:settle:deposit:"):
		return "virtual_account_deposit_settlement"
	case strings.HasPrefix(idempotencyKey, "campaign:fund:"):
		return "campaign_funding"
	case strings.HasPrefix(idempotencyKey, "campaign:award:"):
		return "campaign_award"
	case strings.HasPrefix(idempotencyKey, "campaign:refund:"):
		return "campaign_refund"
	case strings.HasPrefix(idempotencyKey, "payout:reserve:"):
		return "payout_reserve"
	case strings.HasPrefix(idempotencyKey, "payout:complete:"):
		return "payout_complete"
	case strings.HasPrefix(idempotencyKey, "payout:release:"):
		return "payout_release"
	default:
		return "ledger_entry"
	}
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func uuidPtrEqual(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func stringPtrEqual(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
