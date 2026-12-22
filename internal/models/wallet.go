package models

import (
	"encoding/json"
	"strings"
	"time"
	"uuid"
)

// Supported ledger account types. User wallets are liabilities split into
// pending and available buckets; provider clearing is an asset account.
const (
	LedgerAccountTypeUserWallet         = "user_wallet"
	LedgerAccountTypeProviderClearing   = "provider_clearing"
	LedgerAccountTypeCampaignReserve    = "campaign_reserve"
	LedgerAccountTypeCreatorPayable     = "creator_payable"
	LedgerAccountTypePayoutPending      = "payout_pending"
	LedgerAccountTypePlatformRevenue    = "platform_revenue"
	LedgerAccountTypeProviderFeeExpense = "provider_fee_expense"
	LedgerAccountTypeRefundPayable      = "refund_payable"

	LedgerNormalSideDebit  = "debit"
	LedgerNormalSideCredit = "credit"

	LedgerDirectionDebit  = "debit"
	LedgerDirectionCredit = "credit"

	WalletBucketPending   = "pending"
	WalletBucketAvailable = "available"

	CurrencyNGN  = "NGN"
	CurrencyUSD  = "USD"
	CurrencyGHS  = "GHS"
	CurrencyKES  = "KES"
	CurrencyZAR  = "ZAR"
	CurrencyUGX  = "UGX"
	CurrencyTZS  = "TZS"
	CurrencyRWF  = "RWF"
	CurrencyZMW  = "ZMW"
	CurrencyMWK  = "MWK"
	CurrencyXAF  = "XAF"
	CurrencyXOF  = "XOF"
	CurrencyEGP  = "EGP"
	CurrencyMAD  = "MAD"
	CurrencyMUR  = "MUR"
	CurrencyETB  = "ETB"
	CurrencyGBP  = "GBP"
	CurrencyEUR  = "EUR"
	CurrencyCAD  = "CAD"
	CurrencyAUD  = "AUD"
	CurrencyUSDT = "USDT"
	CurrencyUSDC = "USDC"
)

// SupportedFiatCurrencies are the fiat wallet/settlement currencies supported
// by the currency catalog. All use two decimal minor units in the billing API.
var SupportedFiatCurrencies = []string{
	CurrencyNGN, CurrencyUSD, CurrencyGHS, CurrencyKES, CurrencyZAR,
	CurrencyUGX, CurrencyTZS, CurrencyRWF, CurrencyZMW, CurrencyMWK,
	CurrencyXAF, CurrencyXOF, CurrencyEGP, CurrencyMAD, CurrencyMUR,
	CurrencyETB, CurrencyGBP, CurrencyEUR, CurrencyCAD, CurrencyAUD,
}

// SupportedStablecoinCurrencies are the stablecoin funding/payout rails.
var SupportedStablecoinCurrencies = []string{CurrencyUSDT, CurrencyUSDC}

var fiatCurrencySet = func() map[string]struct{} {
	set := make(map[string]struct{}, len(SupportedFiatCurrencies))
	for _, code := range SupportedFiatCurrencies {
		set[code] = struct{}{}
	}
	return set
}()

var stablecoinCurrencySet = func() map[string]struct{} {
	set := make(map[string]struct{}, len(SupportedStablecoinCurrencies))
	for _, code := range SupportedStablecoinCurrencies {
		set[code] = struct{}{}
	}
	return set
}()

// NationalityBaseCurrency maps supported nationalities to their single wallet
// base fiat currency. Unsupported nationalities fall back to USD.
var NationalityBaseCurrency = map[string]string{
	"NG": CurrencyNGN,
	"GH": CurrencyGHS,
	"KE": CurrencyKES,
	"ZA": CurrencyZAR,
	"UG": CurrencyUGX,
	"TZ": CurrencyTZS,
	"RW": CurrencyRWF,
	"ZM": CurrencyZMW,
	"MW": CurrencyMWK,
	"CM": CurrencyXAF,
	"CI": CurrencyXOF,
	"SN": CurrencyXOF,
	"BJ": CurrencyXOF,
	"BF": CurrencyXOF,
	"TG": CurrencyXOF,
	"ML": CurrencyXOF,
	"NE": CurrencyXOF,
	"GW": CurrencyXOF,
	"EG": CurrencyEGP,
	"MA": CurrencyMAD,
	"MU": CurrencyMUR,
	"ET": CurrencyETB,
	"GB": CurrencyGBP,
	"US": CurrencyUSD,
	"CA": CurrencyCAD,
	"AU": CurrencyAUD,
	"DE": CurrencyEUR,
	"FR": CurrencyEUR,
	"ES": CurrencyEUR,
	"IT": CurrencyEUR,
	"NL": CurrencyEUR,
	"PT": CurrencyEUR,
	"IE": CurrencyEUR,
	"AT": CurrencyEUR,
	"BE": CurrencyEUR,
	"FI": CurrencyEUR,
	"GR": CurrencyEUR,
	"SK": CurrencyEUR,
	"SI": CurrencyEUR,
	"EE": CurrencyEUR,
	"LV": CurrencyEUR,
	"LT": CurrencyEUR,
	"LU": CurrencyEUR,
	"CY": CurrencyEUR,
	"MT": CurrencyEUR,
	"HR": CurrencyEUR,
}

// BaseCurrencyForNationality returns the user's single wallet currency.
func BaseCurrencyForNationality(nationality string) string {
	code := strings.ToUpper(strings.TrimSpace(nationality))
	if currency, ok := NationalityBaseCurrency[code]; ok {
		return currency
	}
	return CurrencyUSD
}

// IsValidNationality reports whether code is a two-letter ISO country code.
func IsValidNationality(code string) bool {
	if len(code) != 2 {
		return false
	}
	for i := 0; i < len(code); i++ {
		if code[i] < 'A' || code[i] > 'Z' {
			return false
		}
	}
	return true
}

func IsSupportedFiatCurrency(code string) bool {
	_, ok := fiatCurrencySet[strings.ToUpper(strings.TrimSpace(code))]
	return ok
}

func IsSupportedStablecoin(code string) bool {
	_, ok := stablecoinCurrencySet[strings.ToUpper(strings.TrimSpace(code))]
	return ok
}

func IsSupportedCurrency(code string) bool {
	return IsSupportedFiatCurrency(code) || IsSupportedStablecoin(code)
}

func CurrencyDecimals(code string) int {
	if IsSupportedStablecoin(code) {
		return 6
	}
	return 2
}

// StablecoinConvertibleFiatCurrencies are the fiat currencies Flutterwave
// currently supports for fiat <-> USDT/USDC conversions.
var StablecoinConvertibleFiatCurrencies = []string{
	CurrencyNGN, CurrencyUSD, CurrencyGBP, CurrencyEUR, CurrencyGHS,
	CurrencyUGX, CurrencyZAR, CurrencyKES, CurrencyRWF, CurrencyTZS,
	CurrencyMWK, CurrencyXOF, CurrencyXAF,
}

var stablecoinConvertibleFiatSet = func() map[string]struct{} {
	set := make(map[string]struct{}, len(StablecoinConvertibleFiatCurrencies))
	for _, code := range StablecoinConvertibleFiatCurrencies {
		set[code] = struct{}{}
	}
	return set
}()

// IsStablecoinConvertibleFiat reports whether a fiat currency can be converted
// to and from USDT/USDC on Flutterwave.
func IsStablecoinConvertibleFiat(code string) bool {
	_, ok := stablecoinConvertibleFiatSet[strings.ToUpper(strings.TrimSpace(code))]
	return ok
}

// SupportedStablecoinNetworks are the outbound Flutterwave stablecoin
// withdrawal networks supported by Top1. Solana is only a network for
// USDT/USDC and is not a native asset.
var SupportedStablecoinNetworks = []string{"POLYGON", "SOLANA", "ETHEREUM", "BASE"}

var stablecoinNetworkSet = func() map[string]struct{} {
	set := make(map[string]struct{}, len(SupportedStablecoinNetworks))
	for _, code := range SupportedStablecoinNetworks {
		set[code] = struct{}{}
	}
	return set
}()

// NormalizeStablecoinNetwork maps Flutterwave network identifiers such as
// polygon_mainnet to their uppercase transfer network code.
func NormalizeStablecoinNetwork(raw string) string {
	network := strings.ToUpper(strings.TrimSpace(raw))
	network = strings.TrimSuffix(network, "_MAINNET")
	switch network {
	case "ETH", "ETHEREUM":
		return "ETHEREUM"
	case "POLYGON":
		return "POLYGON"
	case "BASE":
		return "BASE"
	case "SOLANA", "SOL":
		return "SOLANA"
	default:
		return network
	}
}

func IsSupportedStablecoinNetwork(raw string) bool {
	_, ok := stablecoinNetworkSet[NormalizeStablecoinNetwork(raw)]
	return ok
}

// LedgerAccount is one account in the chart of accounts. BalanceMinor is
// signed in the account's normal direction and is always non-negative.
type LedgerAccount struct {
	ID           uuid.UUID  `json:"id"`
	AccountKey   string     `json:"account_key"`
	AccountType  string     `json:"account_type"`
	Currency     string     `json:"currency"`
	NormalSide   string     `json:"normal_side"`
	OwnerUserID  *uuid.UUID `json:"owner_user_id,omitempty"`
	WalletBucket *string    `json:"wallet_bucket,omitempty"`
	BalanceMinor int64      `json:"balance_minor"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// LedgerEntry is one debit or credit line of a ledger transaction.
type LedgerEntry struct {
	ID            uuid.UUID `json:"id"`
	TransactionID uuid.UUID `json:"transaction_id"`
	AccountID     uuid.UUID `json:"account_id"`
	Currency      string    `json:"currency"`
	Direction     string    `json:"direction"`
	AmountMinor   int64     `json:"amount_minor"`
	CreatedAt     time.Time `json:"created_at"`
}

// LedgerTransaction is an immutable, balanced set of entries.
type LedgerTransaction struct {
	ID                    uuid.UUID       `json:"id"`
	IdempotencyKey        string          `json:"idempotency_key"`
	Description           string          `json:"description"`
	Currency              string          `json:"currency"`
	Metadata              json.RawMessage `json:"metadata"`
	ReversesTransactionID *uuid.UUID      `json:"reverses_transaction_id,omitempty"`
	CreatedAt             time.Time       `json:"created_at"`
	Entries               []LedgerEntry   `json:"entries"`
}

// WalletSummary is the user-facing balance view for one currency wallet.
type WalletSummary struct {
	ID                    uuid.UUID `json:"id"`
	Currency              string    `json:"currency"`
	PendingBalanceMinor   int64     `json:"pending_balance_minor"`
	AvailableBalanceMinor int64     `json:"available_balance_minor"`
	TotalBalanceMinor     int64     `json:"total_balance_minor"`
	CreatedAt             time.Time `json:"created_at"`
	UpdatedAt             time.Time `json:"updated_at"`
}

// WalletListResponse is returned by GET /api/v1/wallet.
type WalletListResponse struct {
	Wallets []WalletSummary `json:"wallets"`
}

// WalletEntry is one wallet activity row returned by
// GET /api/v1/wallet/transactions. Successful Flutterwave funding entries are
// projected to the available bucket with status settled once their immediate
// settlement transaction exists.
type WalletEntry struct {
	ID                      uuid.UUID  `json:"id"`
	TransactionID           uuid.UUID  `json:"transaction_id"`
	Description             string     `json:"description"`
	Currency                string     `json:"currency"`
	WalletBucket            string     `json:"wallet_bucket"`
	Direction               string     `json:"direction"`
	AmountMinor             int64      `json:"amount_minor"`
	Status                  string     `json:"status"`
	Type                    string     `json:"type"`
	PaymentMethod           string     `json:"payment_method,omitempty"`
	Provider                string     `json:"provider,omitempty"`
	ProviderTransactionID   string     `json:"provider_transaction_id,omitempty"`
	ProviderReference       string     `json:"provider_reference,omitempty"`
	TxRef                   string     `json:"tx_ref,omitempty"`
	Reference               string     `json:"reference,omitempty"`
	SettlementTransactionID *uuid.UUID `json:"settlement_transaction_id,omitempty"`
	SettledAt               *time.Time `json:"settled_at,omitempty"`
	CreatedAt               time.Time  `json:"created_at"`
}

// WalletTransactionEntry is one owner-visible wallet ledger line inside a
// transaction detail response.
type WalletTransactionEntry struct {
	ID           uuid.UUID `json:"id"`
	WalletBucket string    `json:"wallet_bucket"`
	Direction    string    `json:"direction"`
	AmountMinor  int64     `json:"amount_minor"`
	CreatedAt    time.Time `json:"created_at"`
}

// WalletTransactionDetail is returned by
// GET /api/v1/wallet/transactions/:transactionId.
type WalletTransactionDetail struct {
	TransactionID           uuid.UUID                `json:"transaction_id"`
	Description             string                   `json:"description"`
	Currency                string                   `json:"currency"`
	AmountMinor             int64                    `json:"amount_minor"`
	Direction               string                   `json:"direction"`
	WalletBucket            string                   `json:"wallet_bucket"`
	Status                  string                   `json:"status"`
	Type                    string                   `json:"type"`
	PaymentMethod           string                   `json:"payment_method,omitempty"`
	Provider                string                   `json:"provider,omitempty"`
	ProviderTransactionID   string                   `json:"provider_transaction_id,omitempty"`
	ProviderReference       string                   `json:"provider_reference,omitempty"`
	TxRef                   string                   `json:"tx_ref,omitempty"`
	Reference               string                   `json:"reference,omitempty"`
	SettlementTransactionID *uuid.UUID               `json:"settlement_transaction_id,omitempty"`
	ReversesTransactionID   *uuid.UUID               `json:"reverses_transaction_id,omitempty"`
	Entries                 []WalletTransactionEntry `json:"entries"`
	Metadata                map[string]string        `json:"metadata,omitempty"`
	CreatedAt               time.Time                `json:"created_at"`
	SettledAt               *time.Time               `json:"settled_at,omitempty"`
}

// WalletReceiptUser is the receipt copy of the authenticated account holder.
type WalletReceiptUser struct {
	ID        uuid.UUID `json:"id"`
	FirstName string    `json:"first_name,omitempty"`
	LastName  string    `json:"last_name,omitempty"`
	Email     string    `json:"email,omitempty"`
}

// WalletReceipt is the JSON and PDF receipt payload for one owner-visible
// wallet ledger transaction.
type WalletReceipt struct {
	ReceiptNumber         string            `json:"receipt_number"`
	IssuedAt              time.Time         `json:"issued_at"`
	User                  WalletReceiptUser `json:"user"`
	TransactionID         uuid.UUID         `json:"transaction_id"`
	Description           string            `json:"description"`
	AmountMinor           int64             `json:"amount_minor"`
	AmountDisplay         string            `json:"amount_display"`
	Currency              string            `json:"currency"`
	Direction             string            `json:"direction"`
	Status                string            `json:"status"`
	Type                  string            `json:"type"`
	PaymentMethod         string            `json:"payment_method,omitempty"`
	Provider              string            `json:"provider,omitempty"`
	ProviderTransactionID string            `json:"provider_transaction_id,omitempty"`
	ProviderReference     string            `json:"provider_reference,omitempty"`
	TxRef                 string            `json:"tx_ref,omitempty"`
	Reference             string            `json:"reference,omitempty"`
	WalletBucket          string            `json:"wallet_bucket"`
	CreatedAt             time.Time         `json:"created_at"`
	SettledAt             *time.Time        `json:"settled_at,omitempty"`
}

// WalletTransactionsResponse is returned by GET /api/v1/wallet/transactions.
type WalletTransactionsResponse struct {
	Transactions []WalletEntry `json:"transactions"`
	Limit        int           `json:"limit"`
	Offset       int           `json:"offset"`
}
