package models

import (
	"time"
	"uuid"
)

const (
	PayoutStatusPending    = "pending"
	PayoutStatusProcessing = "processing"
	PayoutStatusPaid       = "paid"
	PayoutStatusFailed     = "failed"
	PayoutStatusCancelled  = "cancelled"
)

type Payout struct {
	ID                     uuid.UUID  `json:"id"`
	UserID                 uuid.UUID  `json:"user_id"`
	Provider               string     `json:"provider"`
	ProviderReference      string     `json:"provider_reference"`
	ProviderTransferID     *string    `json:"provider_transfer_id,omitempty"`
	Currency               string     `json:"currency"`
	AmountMinor            int64      `json:"amount_minor"`
	DestinationCurrency    string     `json:"destination_currency"`
	DestinationType        string     `json:"destination_type"`
	DestinationAmountMinor int64      `json:"destination_amount_minor"`
	Corridor               string     `json:"corridor"`
	AccountBank            string     `json:"account_bank"`
	AccountNumberMasked    string     `json:"account_number_masked"`
	AccountName            *string    `json:"account_name,omitempty"`
	Status                 string     `json:"status"`
	ProviderStatus         *string    `json:"provider_status,omitempty"`
	FeeMinor               int64      `json:"fee_minor"`
	FeeCurrency            *string    `json:"fee_currency,omitempty"`
	ConversionAmountMinor  int64      `json:"conversion_amount_minor,omitempty"`
	ConversionFeeMinor     int64      `json:"conversion_fee_minor,omitempty"`
	ConversionFeeCurrency  *string    `json:"conversion_fee_currency,omitempty"`
	ConversionTransferID   *string    `json:"conversion_transfer_id,omitempty"`
	FailureReason          *string    `json:"failure_reason,omitempty"`
	ReserveLedgerTxID      *uuid.UUID `json:"reserve_ledger_transaction_id,omitempty"`
	CompletionLedgerTxID   *uuid.UUID `json:"completion_ledger_transaction_id,omitempty"`
	ReleaseLedgerTxID      *uuid.UUID `json:"release_ledger_transaction_id,omitempty"`
	CompletedAt            *time.Time `json:"completed_at,omitempty"`
	CreatedAt              time.Time  `json:"created_at"`
	UpdatedAt              time.Time  `json:"updated_at"`

	ClientIdempotencyKey   *string `json:"-"`
	AccountNumberEncrypted []byte  `json:"-"`
	AccountNumberLast4     string  `json:"-"`
	PayoutDetailsEncrypted []byte  `json:"-"`
}

type PayoutListResponse struct {
	Payouts []Payout `json:"payouts"`
	Limit   int      `json:"limit"`
	Offset  int      `json:"offset"`
}

// PayoutQuote is an explicit quote for a fiat bank or USDT/USDC wallet payout
// across currencies. Provider and conversion fees are never silently netted
// from creator earnings or campaign budgets.
type PayoutQuote struct {
	SourceCurrency         string `json:"source_currency"`
	SourceAmountMinor      int64  `json:"source_amount_minor"`
	DestinationCurrency    string `json:"destination_currency"`
	DestinationType        string `json:"destination_type"`
	DestinationAmountMinor int64  `json:"destination_amount_minor"`
	RecipientAmountMinor   int64  `json:"recipient_amount_minor"`
	ProviderFeeMinor       int64  `json:"provider_fee_minor"`
	ProviderFeeCurrency    string `json:"provider_fee_currency"`
	ConversionAmountMinor  int64  `json:"conversion_amount_minor,omitempty"`
	ConversionFeeMinor     int64  `json:"conversion_fee_minor,omitempty"`
	ConversionFeeCurrency  string `json:"conversion_fee_currency,omitempty"`
	Rate                   string `json:"rate,omitempty"`
}
