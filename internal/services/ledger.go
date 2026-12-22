package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"uuid"

	"top1/internal/models"
	"top1/internal/repo"
)

var (
	ErrLedgerInvalidAccount       = repo.ErrLedgerInvalidAccount
	ErrLedgerInvalidPosting       = repo.ErrLedgerInvalidPosting
	ErrLedgerInvalidCurrency      = repo.ErrLedgerInvalidCurrency
	ErrLedgerAccountNotFound      = repo.ErrLedgerAccountNotFound
	ErrLedgerAccountMismatch      = repo.ErrLedgerAccountMismatch
	ErrLedgerTransactionNotFound  = repo.ErrLedgerTransactionNotFound
	ErrLedgerIdempotencyConflict  = repo.ErrLedgerIdempotencyConflict
	ErrLedgerCurrencyMismatch     = repo.ErrLedgerCurrencyMismatch
	ErrLedgerInsufficientFunds    = repo.ErrLedgerInsufficientFunds
	ErrLedgerAlreadyReversed      = repo.ErrLedgerAlreadyReversed
	ErrLedgerInvalidReversal      = repo.ErrLedgerInvalidReversal
	ErrLedgerWalletNotFound       = repo.ErrLedgerWalletNotFound
	ErrLedgerInvalidUserID        = errors.New("invalid user id")
	ErrLedgerInvalidTransactionID = errors.New("invalid ledger transaction id")
)

const (
	defaultWalletTransactionsLimit = 20
	maxWalletTransactionsLimit     = 100
)

type LedgerService struct {
	ledgerRepo *repo.LedgerRepository
	authRepo   *repo.AuthRepository
}

func NewLedgerService(ledgerRepo *repo.LedgerRepository) *LedgerService {
	return &LedgerService{ledgerRepo: ledgerRepo}
}

// SetAuthRepository enables user details on wallet receipts. It is optional;
// ledger operations and detail endpoints work without it.
func (s *LedgerService) SetAuthRepository(authRepo *repo.AuthRepository) {
	s.authRepo = authRepo
}

type PostingEntry struct {
	AccountID   uuid.UUID
	Direction   string
	AmountMinor int64
}

type PostingRequest struct {
	IdempotencyKey        string
	Description           string
	Currency              string
	Metadata              map[string]any
	ReversesTransactionID *uuid.UUID
	Entries               []PostingEntry
}

// EnsureAccount validates an account specification, derives its normal side
// from its type, and idempotently creates it.
func (s *LedgerService) EnsureAccount(
	ctx context.Context,
	accountKey string,
	accountType string,
	currency string,
	ownerUserID *uuid.UUID,
	walletBucket *string,
) (*models.LedgerAccount, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	accountKey = strings.TrimSpace(accountKey)
	if accountKey == "" {
		return nil, ErrLedgerInvalidAccount
	}

	normalCurrency, err := normalizeLedgerCurrency(currency)
	if err != nil {
		return nil, err
	}

	normalSide, err := normalSideForAccountType(accountType)
	if err != nil {
		return nil, err
	}

	if accountType == models.LedgerAccountTypeUserWallet {
		if ownerUserID == nil || walletBucket == nil {
			return nil, ErrLedgerInvalidAccount
		}
		if *walletBucket != models.WalletBucketPending &&
			*walletBucket != models.WalletBucketAvailable {
			return nil, ErrLedgerInvalidAccount
		}
		if accountKey != repo.UserWalletAccountKey(*ownerUserID, normalCurrency, *walletBucket) {
			return nil, ErrLedgerInvalidAccount
		}
	} else {
		if walletBucket != nil {
			return nil, ErrLedgerInvalidAccount
		}
	}

	return s.ledgerRepo.EnsureAccount(ctx, repo.EnsureLedgerAccountParams{
		AccountKey:   accountKey,
		AccountType:  accountType,
		Currency:     normalCurrency,
		NormalSide:   normalSide,
		OwnerUserID:  ownerUserID,
		WalletBucket: walletBucket,
	})
}

// Post validates and writes a balanced ledger transaction. The bool result is
// true when this call created the transaction and false when it returned an
// existing transaction for the same idempotency key.
func (s *LedgerService) Post(
	ctx context.Context,
	request PostingRequest,
) (*models.LedgerTransaction, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	idempotencyKey := strings.TrimSpace(request.IdempotencyKey)
	if idempotencyKey == "" {
		return nil, false, ErrLedgerInvalidPosting
	}

	currency, err := normalizeLedgerCurrency(request.Currency)
	if err != nil {
		return nil, false, err
	}

	if len(request.Entries) < 2 {
		return nil, false, ErrLedgerInvalidPosting
	}

	var (
		debitTotal  int64
		creditTotal int64
		entries     = make([]repo.PostingEntryParams, 0, len(request.Entries))
	)

	for _, entry := range request.Entries {
		if entry.AccountID == uuid.Nil() || entry.AmountMinor <= 0 {
			return nil, false, ErrLedgerInvalidPosting
		}

		switch entry.Direction {
		case models.LedgerDirectionDebit:
			debitTotal, err = checkedLedgerSum(debitTotal, entry.AmountMinor)
		case models.LedgerDirectionCredit:
			creditTotal, err = checkedLedgerSum(creditTotal, entry.AmountMinor)
		default:
			return nil, false, ErrLedgerInvalidPosting
		}
		if err != nil {
			return nil, false, err
		}

		entries = append(entries, repo.PostingEntryParams{
			AccountID:   entry.AccountID,
			Direction:   entry.Direction,
			AmountMinor: entry.AmountMinor,
		})
	}

	if debitTotal != creditTotal {
		return nil, false, fmt.Errorf("%w: debits and credits must match", ErrLedgerInvalidPosting)
	}

	metadata := []byte("{}")
	if request.Metadata != nil {
		metadata, err = json.Marshal(request.Metadata)
		if err != nil {
			return nil, false, fmt.Errorf("%w: invalid metadata", ErrLedgerInvalidPosting)
		}
	}

	transaction, created, err := s.ledgerRepo.PostTransaction(ctx, repo.PostTransactionParams{
		ID:                    uuid.New(),
		IdempotencyKey:        idempotencyKey,
		Description:           strings.TrimSpace(request.Description),
		Currency:              currency,
		Metadata:              metadata,
		ReversesTransactionID: request.ReversesTransactionID,
		Entries:               entries,
	})
	if err != nil {
		return nil, false, err
	}

	return transaction, created, nil
}

// Reverse posts an equal and opposite transaction. Repeating the reversal for
// the same original transaction returns the existing reversal transaction.
func (s *LedgerService) Reverse(
	ctx context.Context,
	transactionID uuid.UUID,
	idempotencyKey string,
	description string,
) (*models.LedgerTransaction, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	original, err := s.ledgerRepo.GetTransactionWithEntries(ctx, transactionID)
	if err != nil {
		return nil, err
	}
	if original.ReversesTransactionID != nil {
		return nil, ErrLedgerInvalidReversal
	}

	existing, err := s.ledgerRepo.GetTransactionByReversesID(ctx, transactionID)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, ErrLedgerTransactionNotFound) {
		return nil, err
	}

	key := strings.TrimSpace(idempotencyKey)
	if key == "" {
		key = "reversal:" + original.ID.String()
	}
	desc := strings.TrimSpace(description)
	if desc == "" {
		desc = "Reversal of ledger transaction " + original.ID.String()
	}

	reversedEntries := make([]PostingEntry, 0, len(original.Entries))
	for _, entry := range original.Entries {
		direction := models.LedgerDirectionCredit
		if entry.Direction == models.LedgerDirectionCredit {
			direction = models.LedgerDirectionDebit
		}
		reversedEntries = append(reversedEntries, PostingEntry{
			AccountID:   entry.AccountID,
			Direction:   direction,
			AmountMinor: entry.AmountMinor,
		})
	}

	originalID := original.ID
	transaction, _, err := s.Post(ctx, PostingRequest{
		IdempotencyKey:        key,
		Description:           desc,
		Currency:              original.Currency,
		ReversesTransactionID: &originalID,
		Entries:               reversedEntries,
	})
	if err != nil {
		return nil, err
	}
	return transaction, nil
}

// WalletSummaries lazily provisions the single nationality-based wallet for
// existing users and returns its pending/available balances.
func (s *LedgerService) WalletSummaries(
	ctx context.Context,
	userID string,
) (*models.WalletListResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	parsedUserID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, ErrLedgerInvalidUserID
	}

	wallets, err := s.ledgerRepo.EnsureUserWallets(ctx, parsedUserID)
	if err != nil {
		return nil, err
	}

	return &models.WalletListResponse{Wallets: wallets}, nil
}

// WalletTransactions returns wallet ledger entries for the authenticated user.
func (s *LedgerService) WalletTransactions(
	ctx context.Context,
	userID string,
	currencyRaw string,
	limit int,
	offset int,
) (*models.WalletTransactionsResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	parsedUserID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, ErrLedgerInvalidUserID
	}

	currency := ""
	if strings.TrimSpace(currencyRaw) != "" {
		currency, err = normalizeLedgerCurrency(currencyRaw)
		if err != nil {
			return nil, err
		}
	}

	if limit <= 0 {
		limit = defaultWalletTransactionsLimit
	}
	if limit > maxWalletTransactionsLimit {
		limit = maxWalletTransactionsLimit
	}
	if offset < 0 {
		offset = 0
	}

	// Reading transactions also lazily backfills wallets for pre-ledger users.
	if _, err := s.ledgerRepo.EnsureUserWallets(ctx, parsedUserID); err != nil {
		return nil, err
	}

	entries, err := s.ledgerRepo.ListWalletEntries(ctx, parsedUserID, currency, limit, offset)
	if err != nil {
		return nil, err
	}

	return &models.WalletTransactionsResponse{
		Transactions: entries,
		Limit:        limit,
		Offset:       offset,
	}, nil
}

func normalizeLedgerCurrency(raw string) (string, error) {
	currency := strings.ToUpper(strings.TrimSpace(raw))
	if !models.IsSupportedCurrency(currency) {
		return "", ErrLedgerInvalidCurrency
	}
	return currency, nil
}

func normalSideForAccountType(accountType string) (string, error) {
	switch accountType {
	case models.LedgerAccountTypeProviderClearing, models.LedgerAccountTypeProviderFeeExpense:
		return models.LedgerNormalSideDebit, nil
	case models.LedgerAccountTypeUserWallet,
		models.LedgerAccountTypeCampaignReserve,
		models.LedgerAccountTypeCreatorPayable,
		models.LedgerAccountTypePayoutPending,
		models.LedgerAccountTypePlatformRevenue,
		models.LedgerAccountTypeRefundPayable:
		return models.LedgerNormalSideCredit, nil
	default:
		return "", ErrLedgerInvalidAccount
	}
}

func checkedLedgerSum(current, add int64) (int64, error) {
	if add > 0 && current > math.MaxInt64-add {
		return 0, fmt.Errorf("%w: amount overflow", ErrLedgerInvalidPosting)
	}
	if add < 0 && current < math.MinInt64-add {
		return 0, fmt.Errorf("%w: amount overflow", ErrLedgerInvalidPosting)
	}
	return current + add, nil
}
