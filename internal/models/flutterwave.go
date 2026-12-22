package models

import (
	"encoding/json"
	"time"
	"uuid"
)

const (
	// PaymentProviderFlutterwave is the only payment provider at launch.
	PaymentProviderFlutterwave = "flutterwave"

	PaymentIntentStatusPending    = "pending"
	PaymentIntentStatusProcessing = "processing"
	PaymentIntentStatusSucceeded  = "succeeded"
	PaymentIntentStatusFailed     = "failed"
	PaymentIntentStatusCancelled  = "cancelled"
	PaymentIntentStatusExpired    = "expired"

	FlutterwaveEventChargeCompleted   = "charge.completed"
	FlutterwaveEventTransferCompleted = "transfer.completed"

	FlutterwaveWebhookStatusReceived   = "received"
	FlutterwaveWebhookStatusProcessing = "processing"
	FlutterwaveWebhookStatusProcessed  = "processed"
	FlutterwaveWebhookStatusIgnored    = "ignored"
	FlutterwaveWebhookStatusFailed     = "failed"

	FlutterwaveOutcomeQueued                 = "queued"
	FlutterwaveOutcomeCredited               = "credited"
	FlutterwaveOutcomePaymentFailed          = "payment_failed"
	FlutterwaveOutcomeAlreadySucceeded       = "already_succeeded"
	FlutterwaveOutcomeUnsupportedEvent       = "unsupported_event"
	FlutterwaveOutcomeUnknownTxRef           = "unknown_tx_ref"
	FlutterwaveOutcomeIntentNotPayable       = "intent_not_payable"
	FlutterwaveOutcomePaymentFailedStale     = "payment_failed_stale"
	FlutterwaveOutcomePayoutPaid             = "payout_paid"
	FlutterwaveOutcomePayoutFailed           = "payout_failed"
	FlutterwaveOutcomePayoutAlreadyFinal     = "payout_already_final"
	FlutterwaveOutcomeUnknownTransfer        = "unknown_transfer"
	FlutterwaveOutcomePayoutProcessing       = "payout_processing"
	FlutterwaveOutcomeConversionCompleted    = "conversion_completed"
	FlutterwaveOutcomeConversionFailed       = "conversion_failed"
	FlutterwaveOutcomeConversionAlreadyFinal = "conversion_already_final"
	FlutterwaveOutcomeConversionProcessing   = "conversion_processing"
)

// PaymentIntent records what Top1 expects a provider charge to pay before a
// checkout is initialized. The authoritative amount and currency are compared
// against the provider's verified transaction before the ledger is credited.
type PaymentIntent struct {
	ID                    uuid.UUID  `json:"id"`
	UserID                uuid.UUID  `json:"user_id"`
	Provider              string     `json:"provider"`
	TxRef                 string     `json:"tx_ref"`
	Currency              string     `json:"currency"`
	AmountMinor           int64      `json:"amount_minor"`
	Status                string     `json:"status"`
	ProviderTransactionID *string    `json:"provider_transaction_id,omitempty"`
	ProviderStatus        *string    `json:"provider_status,omitempty"`
	FailureReason         *string    `json:"failure_reason,omitempty"`
	SucceededAt           *time.Time `json:"succeeded_at,omitempty"`
	CreatedAt             time.Time  `json:"created_at"`
	UpdatedAt             time.Time  `json:"updated_at"`

	ClientIdempotencyKey   *string    `json:"-"`
	CheckoutURL            *string    `json:"checkout_url,omitempty"`
	CheckoutInitializingAt *time.Time `json:"-"`
	CheckoutInitializedAt  *time.Time `json:"checkout_initialized_at,omitempty"`
	CheckoutLastError      *string    `json:"-"`
}

// FlutterwaveWebhookEvent is one archived webhook delivery and its processing
// state. PayloadHash dedupes exact retries from Flutterwave.
type FlutterwaveWebhookEvent struct {
	ID                    uuid.UUID       `json:"id"`
	PayloadHash           string          `json:"payload_hash"`
	EventType             string          `json:"event_type"`
	ProviderTxRef         *string         `json:"provider_tx_ref,omitempty"`
	ProviderTransactionID *string         `json:"provider_transaction_id,omitempty"`
	Payload               json.RawMessage `json:"payload" swaggertype:"object"`
	Status                string          `json:"status"`
	Outcome               *string         `json:"outcome,omitempty"`
	Attempts              int32           `json:"attempts"`
	LastError             *string         `json:"last_error,omitempty"`
	ReceivedAt            time.Time       `json:"received_at"`
	ProcessedAt           *time.Time      `json:"processed_at,omitempty"`
	UpdatedAt             time.Time       `json:"updated_at"`
}
