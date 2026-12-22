package models

import (
	"time"
	"uuid"
)

const (
	CryptoDepositStatusPending  = "pending"
	CryptoDepositStatusCredited = "credited"
	CryptoDepositStatusFailed   = "failed"

	WalletConversionStatusPending    = "pending"
	WalletConversionStatusProcessing = "processing"
	WalletConversionStatusCompleted  = "completed"
	WalletConversionStatusFailed     = "failed"

	PayoutDestinationTypeBank   = "bank"
	PayoutDestinationTypeCrypto = "crypto"
)

// StablecoinDepositAddress is one merchant-level Flutterwave inbound wallet
// address for USDT/USDC deposits. Top1 attributes deposits by verified
// on-chain transaction hash/reference rather than per-user addresses.
type StablecoinDepositAddress struct {
	Coin    string `json:"coin"`
	Network string `json:"network"`
	Address string `json:"address"`
}

// StablecoinDepositConfig is returned by GET /wallet/crypto-deposit-addresses.
type StablecoinDepositConfig struct {
	Enabled          bool                       `json:"enabled"`
	DepositAddresses []StablecoinDepositAddress `json:"deposit_addresses"`
	ConvertibleFiat  []string                   `json:"convertible_fiat_currencies"`
}

// CryptoDeposit is one externally funded USDT/USDC deposit claim verified
// against Flutterwave's wallet statement and converted to the user's base
// fiat wallet.
type CryptoDeposit struct {
	ID                  uuid.UUID         `json:"id"`
	UserID              uuid.UUID         `json:"user_id"`
	Provider            string            `json:"provider"`
	Coin                string            `json:"coin"`
	Network             string            `json:"network"`
	TxHash              string            `json:"tx_hash"`
	Address             string            `json:"address"`
	AmountMinor         int64             `json:"amount_minor"`
	Status              string            `json:"status"`
	ConversionID        *uuid.UUID        `json:"conversion_id,omitempty"`
	LedgerTransactionID *uuid.UUID        `json:"ledger_transaction_id,omitempty"`
	FailureReason       *string           `json:"failure_reason,omitempty"`
	CreatedAt           time.Time         `json:"created_at"`
	UpdatedAt           time.Time         `json:"updated_at"`
	Conversion          *WalletConversion `json:"conversion,omitempty"`
}

// CryptoDepositListResponse is returned by GET /wallet/crypto-deposits.
type CryptoDepositListResponse struct {
	Deposits []CryptoDeposit `json:"deposits"`
	Limit    int             `json:"limit"`
	Offset   int             `json:"offset"`
}

// WalletConversion is one durable provider conversion between the user's base
// fiat wallet and USDT/USDC. Provider fees are recorded explicitly on the row.
type WalletConversion struct {
	ID                     uuid.UUID  `json:"id"`
	UserID                 uuid.UUID  `json:"user_id"`
	Provider               string     `json:"provider"`
	ProviderReference      string     `json:"provider_reference"`
	ProviderTransferID     *string    `json:"provider_transfer_id,omitempty"`
	SourceCurrency         string     `json:"source_currency"`
	DestinationCurrency    string     `json:"destination_currency"`
	SourceAmountMinor      int64      `json:"source_amount_minor"`
	DestinationAmountMinor int64      `json:"destination_amount_minor"`
	FeeMinor               int64      `json:"fee_minor"`
	FeeCurrency            *string    `json:"fee_currency,omitempty"`
	Status                 string     `json:"status"`
	FailureReason          *string    `json:"failure_reason,omitempty"`
	LedgerTransactionID    *uuid.UUID `json:"ledger_transaction_id,omitempty"`
	CompletedAt            *time.Time `json:"completed_at,omitempty"`
	CreatedAt              time.Time  `json:"created_at"`
	UpdatedAt              time.Time  `json:"updated_at"`
}

// WalletConversionListResponse is returned by GET /wallet/conversions.
type WalletConversionListResponse struct {
	Conversions []WalletConversion `json:"conversions"`
	Limit       int                `json:"limit"`
	Offset      int                `json:"offset"`
}
