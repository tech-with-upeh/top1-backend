-- Stablecoin funding deposits and wallet conversions (Phase 8).

-- name: CreateCryptoDeposit :one
INSERT INTO crypto_deposits (
    id,
    user_id,
    provider,
    coin,
    network,
    tx_hash,
    address,
    amount_minor,
    status
)
VALUES ($1, $2, 'flutterwave', $3, $4, $5, $6, $7, 'pending')
ON CONFLICT (provider, coin, network, tx_hash) DO NOTHING
RETURNING
    id,
    user_id,
    provider,
    coin,
    network,
    tx_hash,
    address,
    amount_minor,
    status,
    conversion_id,
    ledger_transaction_id,
    failure_reason,
    created_at,
    updated_at;

-- name: GetCryptoDepositByTx :one
SELECT
    id,
    user_id,
    provider,
    coin,
    network,
    tx_hash,
    address,
    amount_minor,
    status,
    conversion_id,
    ledger_transaction_id,
    failure_reason,
    created_at,
    updated_at
FROM crypto_deposits
WHERE provider = $1
  AND coin = $2
  AND network = $3
  AND tx_hash = $4;

-- name: GetCryptoDepositByID :one
SELECT
    id,
    user_id,
    provider,
    coin,
    network,
    tx_hash,
    address,
    amount_minor,
    status,
    conversion_id,
    ledger_transaction_id,
    failure_reason,
    created_at,
    updated_at
FROM crypto_deposits
WHERE id = $1;

-- name: MarkCryptoDepositCredited :one
UPDATE crypto_deposits
SET
    status = 'credited',
    ledger_transaction_id = $2,
    conversion_id = COALESCE($3, conversion_id),
    failure_reason = NULL,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
RETURNING
    id,
    user_id,
    provider,
    coin,
    network,
    tx_hash,
    address,
    amount_minor,
    status,
    conversion_id,
    ledger_transaction_id,
    failure_reason,
    created_at,
    updated_at;

-- name: MarkCryptoDepositFailed :one
UPDATE crypto_deposits
SET
    status = 'failed',
    failure_reason = $2,
    conversion_id = COALESCE($3, conversion_id),
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status <> 'credited'
RETURNING
    id,
    user_id,
    provider,
    coin,
    network,
    tx_hash,
    address,
    amount_minor,
    status,
    conversion_id,
    ledger_transaction_id,
    failure_reason,
    created_at,
    updated_at;

-- name: ListCryptoDepositsByUser :many
SELECT
    id,
    user_id,
    provider,
    coin,
    network,
    tx_hash,
    address,
    amount_minor,
    status,
    conversion_id,
    ledger_transaction_id,
    failure_reason,
    created_at,
    updated_at
FROM crypto_deposits
WHERE user_id = $1
ORDER BY created_at DESC
LIMIT $2 OFFSET $3;

-- name: CreateWalletConversion :one
INSERT INTO wallet_conversions (
    id,
    user_id,
    provider,
    provider_reference,
    source_currency,
    destination_currency,
    source_amount_minor,
    destination_amount_minor,
    status
)
VALUES ($1, $2, 'flutterwave', $3, $4, $5, $6, $7, 'pending')
RETURNING
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    source_currency,
    destination_currency,
    source_amount_minor,
    destination_amount_minor,
    status,
    failure_reason,
    ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    fee_minor,
    fee_currency;

-- name: GetWalletConversionByID :one
SELECT
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    source_currency,
    destination_currency,
    source_amount_minor,
    destination_amount_minor,
    status,
    failure_reason,
    ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    fee_minor,
    fee_currency
FROM wallet_conversions
WHERE id = $1;

-- name: GetWalletConversionByTransferID :one
SELECT
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    source_currency,
    destination_currency,
    source_amount_minor,
    destination_amount_minor,
    status,
    failure_reason,
    ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    fee_minor,
    fee_currency
FROM wallet_conversions
WHERE provider = $1
  AND provider_transfer_id = $2;

-- name: MarkWalletConversionProcessing :one
UPDATE wallet_conversions
SET
    provider_transfer_id = $2,
    status = 'processing',
    failure_reason = NULL,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = 'pending'
RETURNING
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    source_currency,
    destination_currency,
    source_amount_minor,
    destination_amount_minor,
    status,
    failure_reason,
    ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    fee_minor,
    fee_currency;

-- name: MarkWalletConversionCompleted :one
UPDATE wallet_conversions
SET
    status = 'completed',
    ledger_transaction_id = $2,
    fee_minor = $3,
    fee_currency = $4,
    completed_at = CURRENT_TIMESTAMP,
    failure_reason = NULL,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status IN ('pending', 'processing')
RETURNING
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    source_currency,
    destination_currency,
    source_amount_minor,
    destination_amount_minor,
    status,
    failure_reason,
    ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    fee_minor,
    fee_currency;

-- name: MarkWalletConversionFailed :one
UPDATE wallet_conversions
SET
    status = 'failed',
    failure_reason = $2,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status <> 'completed'
RETURNING
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    source_currency,
    destination_currency,
    source_amount_minor,
    destination_amount_minor,
    status,
    failure_reason,
    ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    fee_minor,
    fee_currency;

-- name: ListWalletConversionsForReconciliation :many
SELECT
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    source_currency,
    destination_currency,
    source_amount_minor,
    destination_amount_minor,
    status,
    failure_reason,
    ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    fee_minor,
    fee_currency
FROM wallet_conversions
WHERE status IN ('pending', 'processing')
  AND provider_transfer_id IS NOT NULL
  AND updated_at < CURRENT_TIMESTAMP - INTERVAL '15 seconds'
ORDER BY updated_at ASC
LIMIT $1;

-- name: MarkWalletConversionDestinationAmount :one
UPDATE wallet_conversions
SET
    destination_amount_minor = $2,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status IN ('pending', 'processing')
RETURNING
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    source_currency,
    destination_currency,
    source_amount_minor,
    destination_amount_minor,
    status,
    failure_reason,
    ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    fee_minor,
    fee_currency;


-- name: SetCryptoDepositConversion :one
UPDATE crypto_deposits
SET
    conversion_id = $2,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
RETURNING
    id,
    user_id,
    provider,
    coin,
    network,
    tx_hash,
    address,
    amount_minor,
    status,
    conversion_id,
    ledger_transaction_id,
    failure_reason,
    created_at,
    updated_at;

-- name: GetCryptoDepositByConversionID :one
SELECT
    id,
    user_id,
    provider,
    coin,
    network,
    tx_hash,
    address,
    amount_minor,
    status,
    conversion_id,
    ledger_transaction_id,
    failure_reason,
    created_at,
    updated_at
FROM crypto_deposits
WHERE conversion_id = $1;

-- name: GetWalletConversionByReference :one
SELECT
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    source_currency,
    destination_currency,
    source_amount_minor,
    destination_amount_minor,
    status,
    failure_reason,
    ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    fee_minor,
    fee_currency
FROM wallet_conversions
WHERE provider = $1
  AND provider_reference = $2;

-- name: ListWalletConversionsByUser :many
SELECT
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    source_currency,
    destination_currency,
    source_amount_minor,
    destination_amount_minor,
    status,
    failure_reason,
    ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    fee_minor,
    fee_currency
FROM wallet_conversions
WHERE user_id = $1
ORDER BY created_at DESC
LIMIT $2 OFFSET $3;
