package services

import (
	"context"
	"errors"
	"testing"
	"uuid"

	"top1/internal/models"
)

func TestNormalizeLedgerCurrency(t *testing.T) {
	valid := map[string]string{
		"NGN":    "NGN",
		" usd ":  "USD",
		"eUr":    "EUR",
		" ngn\n": "NGN",
	}
	for input, want := range valid {
		got, err := normalizeLedgerCurrency(input)
		if err != nil {
			t.Fatalf("normalizeLedgerCurrency(%q) error: %v", input, err)
		}
		if got != want {
			t.Fatalf("normalizeLedgerCurrency(%q) = %q, want %q", input, got, want)
		}
	}

	for _, input := range []string{"", "US", "USDD", "U1D", "NG$", "₦NG"} {
		if _, err := normalizeLedgerCurrency(input); !errors.Is(err, ErrLedgerInvalidCurrency) {
			t.Fatalf("normalizeLedgerCurrency(%q) error = %v, want ErrLedgerInvalidCurrency", input, err)
		}
	}
}

func TestNormalSideForAccountType(t *testing.T) {
	debitTypes := []string{
		models.LedgerAccountTypeProviderClearing,
		models.LedgerAccountTypeProviderFeeExpense,
	}
	for _, accountType := range debitTypes {
		side, err := normalSideForAccountType(accountType)
		if err != nil {
			t.Fatalf("normalSideForAccountType(%q): %v", accountType, err)
		}
		if side != models.LedgerNormalSideDebit {
			t.Fatalf("normalSideForAccountType(%q) = %q, want debit", accountType, side)
		}
	}

	creditTypes := []string{
		models.LedgerAccountTypeUserWallet,
		models.LedgerAccountTypeCampaignReserve,
		models.LedgerAccountTypeCreatorPayable,
		models.LedgerAccountTypePayoutPending,
		models.LedgerAccountTypePlatformRevenue,
		models.LedgerAccountTypeRefundPayable,
	}
	for _, accountType := range creditTypes {
		side, err := normalSideForAccountType(accountType)
		if err != nil {
			t.Fatalf("normalSideForAccountType(%q): %v", accountType, err)
		}
		if side != models.LedgerNormalSideCredit {
			t.Fatalf("normalSideForAccountType(%q) = %q, want credit", accountType, side)
		}
	}

	if _, err := normalSideForAccountType("unknown"); !errors.Is(err, ErrLedgerInvalidAccount) {
		t.Fatalf("unknown account type error = %v", err)
	}
}

func TestPostingValidationRejectsInvalidRequests(t *testing.T) {
	service := &LedgerService{}
	accountA := uuid.New()
	accountB := uuid.New()

	cases := []struct {
		name    string
		request PostingRequest
		wantErr error
	}{
		{
			name: "missing idempotency key",
			request: PostingRequest{
				Currency: "NGN",
				Entries: []PostingEntry{
					{AccountID: accountA, Direction: models.LedgerDirectionDebit, AmountMinor: 100},
					{AccountID: accountB, Direction: models.LedgerDirectionCredit, AmountMinor: 100},
				},
			},
		},
		{
			name:    "invalid currency",
			wantErr: ErrLedgerInvalidCurrency,
			request: PostingRequest{
				IdempotencyKey: "invalid-currency",
				Currency:       "NG",
				Entries: []PostingEntry{
					{AccountID: accountA, Direction: models.LedgerDirectionDebit, AmountMinor: 100},
					{AccountID: accountB, Direction: models.LedgerDirectionCredit, AmountMinor: 100},
				},
			},
		},
		{
			name: "single entry",
			request: PostingRequest{
				IdempotencyKey: "single-entry",
				Currency:       "NGN",
				Entries: []PostingEntry{
					{AccountID: accountA, Direction: models.LedgerDirectionDebit, AmountMinor: 100},
				},
			},
		},
		{
			name: "zero amount",
			request: PostingRequest{
				IdempotencyKey: "zero-amount",
				Currency:       "NGN",
				Entries: []PostingEntry{
					{AccountID: accountA, Direction: models.LedgerDirectionDebit, AmountMinor: 0},
					{AccountID: accountB, Direction: models.LedgerDirectionCredit, AmountMinor: 0},
				},
			},
		},
		{
			name: "invalid direction",
			request: PostingRequest{
				IdempotencyKey: "bad-direction",
				Currency:       "NGN",
				Entries: []PostingEntry{
					{AccountID: accountA, Direction: "both", AmountMinor: 100},
					{AccountID: accountB, Direction: models.LedgerDirectionCredit, AmountMinor: 100},
				},
			},
		},
		{
			name: "unbalanced",
			request: PostingRequest{
				IdempotencyKey: "unbalanced",
				Currency:       "NGN",
				Entries: []PostingEntry{
					{AccountID: accountA, Direction: models.LedgerDirectionDebit, AmountMinor: 100},
					{AccountID: accountB, Direction: models.LedgerDirectionCredit, AmountMinor: 99},
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantErr := tc.wantErr
			if wantErr == nil {
				wantErr = ErrLedgerInvalidPosting
			}
			_, _, err := service.Post(context.Background(), tc.request)
			if !errors.Is(err, wantErr) {
				t.Fatalf("Post() error = %v, want %v", err, wantErr)
			}
		})
	}
}

func TestEnsureAccountValidation(t *testing.T) {
	service := &LedgerService{}
	userID := uuid.New()

	if _, err := service.EnsureAccount(context.Background(), "", models.LedgerAccountTypeProviderClearing, "NGN", nil, nil); !errors.Is(err, ErrLedgerInvalidAccount) {
		t.Fatalf("empty key error = %v", err)
	}

	if _, err := service.EnsureAccount(context.Background(), "provider_clearing:flw:NGN", models.LedgerAccountTypeProviderClearing, "NGN", nil, ptrString("pending")); !errors.Is(err, ErrLedgerInvalidAccount) {
		t.Fatalf("non-wallet with bucket error = %v", err)
	}

	if _, err := service.EnsureAccount(context.Background(), "bad-user-wallet-key", models.LedgerAccountTypeUserWallet, "NGN", &userID, ptrString(models.WalletBucketAvailable)); !errors.Is(err, ErrLedgerInvalidAccount) {
		t.Fatalf("user wallet with mismatched key error = %v", err)
	}

	if _, err := service.EnsureAccount(context.Background(), "bad", "not_a_type", "NGN", nil, nil); !errors.Is(err, ErrLedgerInvalidAccount) {
		t.Fatalf("unknown account type error = %v", err)
	}
}

func ptrString(value string) *string { return &value }
