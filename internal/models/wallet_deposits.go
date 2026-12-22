package models

import (
	"time"
	"uuid"
)

const (
	WalletDepositTypeFiatTopup             = "fiat_topup"
	WalletDepositTypeVirtualAccountDeposit = "virtual_account_deposit"
	WalletDepositTypeCryptoDeposit         = "crypto_deposit"
)

// WalletDepositEntry is one unified wallet deposit entry across fiat top-up
// payment intents, NGN virtual-account bank transfers, and external USDT/USDC
// deposits, returned by GET /api/v1/wallet/deposits.
type WalletDepositEntry struct {
	ID                uuid.UUID  `json:"id"`
	Type              string     `json:"type"`
	Status            string     `json:"status"`
	Currency          string     `json:"currency"`
	AmountMinor       int64      `json:"amount_minor"`
	Method            string     `json:"method"`
	Provider          string     `json:"provider,omitempty"`
	ProviderReference string     `json:"provider_reference,omitempty"`
	Reference         string     `json:"reference,omitempty"`
	ConversionID      *uuid.UUID `json:"conversion_id,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

// WalletDepositListResponse is returned by GET /api/v1/wallet/deposits.
type WalletDepositListResponse struct {
	Deposits []WalletDepositEntry `json:"deposits"`
	Limit    int                  `json:"limit"`
	Offset   int                  `json:"offset"`
}
