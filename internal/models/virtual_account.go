package models

import (
	"time"
	"uuid"
)

const (
	FlutterwaveVirtualAccountStatusProvisioning = "provisioning"
	FlutterwaveVirtualAccountStatusActive       = "active"
	FlutterwaveVirtualAccountStatusFailed       = "failed"

	FlutterwaveVirtualAccountIdentityBVN = "bvn"
	FlutterwaveVirtualAccountIdentityNIN = "nin"

	FlutterwaveVirtualAccountDepositStatusPending   = "pending"
	FlutterwaveVirtualAccountDepositStatusSucceeded = "succeeded"
	FlutterwaveVirtualAccountDepositStatusFailed    = "failed"

	FlutterwaveOutcomeVirtualAccountNotActive = "virtual_account_not_active"
)

// FlutterwaveVirtualAccount is a reusable NGN static virtual account assigned
// to one user. Identity number and ciphertext are internal-only and never
// serialized to clients.
type FlutterwaveVirtualAccount struct {
	ID                uuid.UUID  `json:"id"`
	UserID            uuid.UUID  `json:"user_id"`
	Provider          string     `json:"provider"`
	Currency          string     `json:"currency"`
	TxRef             string     `json:"tx_ref"`
	Status            string     `json:"status"`
	AccountNumber     *string    `json:"account_number,omitempty"`
	BankName          *string    `json:"bank_name,omitempty"`
	OrderRef          *string    `json:"order_ref,omitempty"`
	ProviderReference *string    `json:"provider_reference,omitempty"`
	ProvisionedAt     *time.Time `json:"provisioned_at,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
	IdentityType      string     `json:"-"`
	IdentityEncrypted []byte     `json:"-"`
	LastError         *string    `json:"-"`
}

// FlutterwaveVirtualAccountDeposit is one verified bank-transfer funding event
// for a static virtual account, keyed by the provider transaction id.
type FlutterwaveVirtualAccountDeposit struct {
	ID                    uuid.UUID  `json:"id"`
	VirtualAccountID      uuid.UUID  `json:"virtual_account_id"`
	UserID                uuid.UUID  `json:"user_id"`
	Provider              string     `json:"provider"`
	ProviderTransactionID string     `json:"provider_transaction_id"`
	ProviderReference     *string    `json:"provider_reference,omitempty"`
	TxRef                 string     `json:"tx_ref"`
	Currency              string     `json:"currency"`
	AmountMinor           int64      `json:"amount_minor"`
	Status                string     `json:"status"`
	LedgerTransactionID   *uuid.UUID `json:"ledger_transaction_id,omitempty"`
	FailureReason         *string    `json:"failure_reason,omitempty"`
	SucceededAt           *time.Time `json:"succeeded_at,omitempty"`
	CreatedAt             time.Time  `json:"created_at"`
	UpdatedAt             time.Time  `json:"updated_at"`
}

// FlutterwaveVirtualAccountDepositListResponse is returned by the user-scoped
// virtual account deposit history endpoint.
type FlutterwaveVirtualAccountDepositListResponse struct {
	Deposits []FlutterwaveVirtualAccountDeposit `json:"deposits"`
	Limit    int                                `json:"limit"`
	Offset   int                                `json:"offset"`
}
