-- Payouts (Phase 6).

-- name: CreatePayout :one
INSERT INTO payouts (
    id,
    user_id,
    provider,
    provider_reference,
    client_idempotency_key,
    currency,
    amount_minor,
    corridor,
    account_bank,
    account_number_encrypted,
    account_number_last4,
    account_name,
    payout_details_encrypted,
    destination_currency,
    destination_type,
    destination_amount_minor,
    conversion_amount_minor
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
RETURNING
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    client_idempotency_key,
    currency,
    amount_minor,
    corridor,
    account_bank,
    account_number_encrypted,
    account_number_last4,
    account_name,
    status,
    provider_status,
    fee_minor,
    failure_reason,
    reserve_ledger_transaction_id,
    completion_ledger_transaction_id,
    release_ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    payout_details_encrypted,
    destination_currency,
    destination_type,
    destination_amount_minor,
    conversion_transfer_id,
    fee_currency,
    conversion_amount_minor,
    conversion_fee_minor,
    conversion_fee_currency;

-- name: GetPayoutByID :one
SELECT
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    client_idempotency_key,
    currency,
    amount_minor,
    corridor,
    account_bank,
    account_number_encrypted,
    account_number_last4,
    account_name,
    status,
    provider_status,
    fee_minor,
    failure_reason,
    reserve_ledger_transaction_id,
    completion_ledger_transaction_id,
    release_ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    payout_details_encrypted,
    destination_currency,
    destination_type,
    destination_amount_minor,
    conversion_transfer_id,
    fee_currency,
    conversion_amount_minor,
    conversion_fee_minor,
    conversion_fee_currency
FROM payouts
WHERE id = $1;

-- name: GetPayoutByProviderTransferID :one
SELECT
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    client_idempotency_key,
    currency,
    amount_minor,
    corridor,
    account_bank,
    account_number_encrypted,
    account_number_last4,
    account_name,
    status,
    provider_status,
    fee_minor,
    failure_reason,
    reserve_ledger_transaction_id,
    completion_ledger_transaction_id,
    release_ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    payout_details_encrypted,
    destination_currency,
    destination_type,
    destination_amount_minor,
    conversion_transfer_id,
    fee_currency,
    conversion_amount_minor,
    conversion_fee_minor,
    conversion_fee_currency
FROM payouts
WHERE provider = $1
  AND provider_transfer_id = $2;

-- name: GetPayoutByUserAndIdempotencyKey :one
SELECT
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    client_idempotency_key,
    currency,
    amount_minor,
    corridor,
    account_bank,
    account_number_encrypted,
    account_number_last4,
    account_name,
    status,
    provider_status,
    fee_minor,
    failure_reason,
    reserve_ledger_transaction_id,
    completion_ledger_transaction_id,
    release_ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    payout_details_encrypted,
    destination_currency,
    destination_type,
    destination_amount_minor,
    conversion_transfer_id,
    fee_currency,
    conversion_amount_minor,
    conversion_fee_minor,
    conversion_fee_currency
FROM payouts
WHERE user_id = $1
  AND client_idempotency_key = $2;

-- name: ListPayoutsByUser :many
SELECT
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    client_idempotency_key,
    currency,
    amount_minor,
    corridor,
    account_bank,
    account_number_encrypted,
    account_number_last4,
    account_name,
    status,
    provider_status,
    fee_minor,
    failure_reason,
    reserve_ledger_transaction_id,
    completion_ledger_transaction_id,
    release_ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    payout_details_encrypted,
    destination_currency,
    destination_type,
    destination_amount_minor,
    conversion_transfer_id,
    fee_currency,
    conversion_amount_minor,
    conversion_fee_minor,
    conversion_fee_currency
FROM payouts
WHERE user_id = $1
ORDER BY created_at DESC
LIMIT $2 OFFSET $3;

-- name: ListPayoutsAdmin :many
SELECT
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    client_idempotency_key,
    currency,
    amount_minor,
    corridor,
    account_bank,
    account_number_encrypted,
    account_number_last4,
    account_name,
    status,
    provider_status,
    fee_minor,
    failure_reason,
    reserve_ledger_transaction_id,
    completion_ledger_transaction_id,
    release_ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    payout_details_encrypted,
    destination_currency,
    destination_type,
    destination_amount_minor,
    conversion_transfer_id,
    fee_currency,
    conversion_amount_minor,
    conversion_fee_minor,
    conversion_fee_currency
FROM payouts
WHERE ($1 = '' OR status = $1)
ORDER BY created_at DESC
LIMIT $2 OFFSET $3;

-- name: ClaimPayoutProcessing :one
UPDATE payouts
SET
    status = 'processing',
    reserve_ledger_transaction_id = $2,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = 'pending'
  AND reserve_ledger_transaction_id IS NULL
RETURNING
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    client_idempotency_key,
    currency,
    amount_minor,
    corridor,
    account_bank,
    account_number_encrypted,
    account_number_last4,
    account_name,
    status,
    provider_status,
    fee_minor,
    failure_reason,
    reserve_ledger_transaction_id,
    completion_ledger_transaction_id,
    release_ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    payout_details_encrypted,
    destination_currency,
    destination_type,
    destination_amount_minor,
    conversion_transfer_id,
    fee_currency,
    conversion_amount_minor,
    conversion_fee_minor,
    conversion_fee_currency;

-- name: MarkPayoutProviderProcessing :one
UPDATE payouts
SET
    provider_transfer_id = $2,
    provider_status = $3,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = 'processing'
  AND provider_transfer_id IS NULL
RETURNING
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    client_idempotency_key,
    currency,
    amount_minor,
    corridor,
    account_bank,
    account_number_encrypted,
    account_number_last4,
    account_name,
    status,
    provider_status,
    fee_minor,
    failure_reason,
    reserve_ledger_transaction_id,
    completion_ledger_transaction_id,
    release_ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    payout_details_encrypted,
    destination_currency,
    destination_type,
    destination_amount_minor,
    conversion_transfer_id,
    fee_currency,
    conversion_amount_minor,
    conversion_fee_minor,
    conversion_fee_currency;

-- name: MarkPayoutPaid :one
UPDATE payouts
SET
    status = 'paid',
    provider_status = $2,
    fee_minor = $3,
    fee_currency = $4,
    completion_ledger_transaction_id = $5,
    failure_reason = NULL,
    completed_at = CURRENT_TIMESTAMP,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = 'processing'
RETURNING
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    client_idempotency_key,
    currency,
    amount_minor,
    corridor,
    account_bank,
    account_number_encrypted,
    account_number_last4,
    account_name,
    status,
    provider_status,
    fee_minor,
    failure_reason,
    reserve_ledger_transaction_id,
    completion_ledger_transaction_id,
    release_ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    payout_details_encrypted,
    destination_currency,
    destination_type,
    destination_amount_minor,
    conversion_transfer_id,
    fee_currency,
    conversion_amount_minor,
    conversion_fee_minor,
    conversion_fee_currency;

-- name: MarkPayoutFailed :one
UPDATE payouts
SET
    status = 'failed',
    provider_status = $2,
    failure_reason = $3,
    completed_at = CURRENT_TIMESTAMP,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status IN ('pending', 'processing')
RETURNING
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    client_idempotency_key,
    currency,
    amount_minor,
    corridor,
    account_bank,
    account_number_encrypted,
    account_number_last4,
    account_name,
    status,
    provider_status,
    fee_minor,
    failure_reason,
    reserve_ledger_transaction_id,
    completion_ledger_transaction_id,
    release_ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    payout_details_encrypted,
    destination_currency,
    destination_type,
    destination_amount_minor,
    conversion_transfer_id,
    fee_currency,
    conversion_amount_minor,
    conversion_fee_minor,
    conversion_fee_currency;

-- name: MarkPayoutReleased :one
UPDATE payouts
SET
    release_ledger_transaction_id = $2,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND release_ledger_transaction_id IS NULL
RETURNING
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    client_idempotency_key,
    currency,
    amount_minor,
    corridor,
    account_bank,
    account_number_encrypted,
    account_number_last4,
    account_name,
    status,
    provider_status,
    fee_minor,
    failure_reason,
    reserve_ledger_transaction_id,
    completion_ledger_transaction_id,
    release_ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    payout_details_encrypted,
    destination_currency,
    destination_type,
    destination_amount_minor,
    conversion_transfer_id,
    fee_currency,
    conversion_amount_minor,
    conversion_fee_minor,
    conversion_fee_currency;

-- name: RecordPayoutProviderError :one
UPDATE payouts
SET
    provider_status = $2,
    failure_reason = $3,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = 'processing'
RETURNING
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    client_idempotency_key,
    currency,
    amount_minor,
    corridor,
    account_bank,
    account_number_encrypted,
    account_number_last4,
    account_name,
    status,
    provider_status,
    fee_minor,
    failure_reason,
    reserve_ledger_transaction_id,
    completion_ledger_transaction_id,
    release_ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    payout_details_encrypted,
    destination_currency,
    destination_type,
    destination_amount_minor,
    conversion_transfer_id,
    fee_currency,
    conversion_amount_minor,
    conversion_fee_minor,
    conversion_fee_currency;

-- name: ListPayoutsForReconciliation :many
SELECT
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    client_idempotency_key,
    currency,
    amount_minor,
    corridor,
    account_bank,
    account_number_encrypted,
    account_number_last4,
    account_name,
    status,
    provider_status,
    fee_minor,
    failure_reason,
    reserve_ledger_transaction_id,
    completion_ledger_transaction_id,
    release_ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    payout_details_encrypted,
    destination_currency,
    destination_type,
    destination_amount_minor,
    conversion_transfer_id,
    fee_currency,
    conversion_amount_minor,
    conversion_fee_minor,
    conversion_fee_currency
FROM payouts
WHERE status = 'processing'
  AND (provider_transfer_id IS NOT NULL OR conversion_transfer_id IS NOT NULL)
  AND updated_at < CURRENT_TIMESTAMP - INTERVAL '15 seconds'
ORDER BY updated_at ASC
LIMIT $1;


-- name: GetPayoutByConversionTransferID :one
SELECT
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    client_idempotency_key,
    currency,
    amount_minor,
    corridor,
    account_bank,
    account_number_encrypted,
    account_number_last4,
    account_name,
    status,
    provider_status,
    fee_minor,
    failure_reason,
    reserve_ledger_transaction_id,
    completion_ledger_transaction_id,
    release_ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    payout_details_encrypted,
    destination_currency,
    destination_type,
    destination_amount_minor,
    conversion_transfer_id,
    fee_currency,
    conversion_amount_minor,
    conversion_fee_minor,
    conversion_fee_currency
FROM payouts
WHERE conversion_transfer_id = $1;

-- name: MarkPayoutConversionProcessing :one
UPDATE payouts
SET
    conversion_transfer_id = $2,
    provider_status = $3,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = 'processing'
  AND conversion_transfer_id IS NULL
RETURNING
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    client_idempotency_key,
    currency,
    amount_minor,
    corridor,
    account_bank,
    account_number_encrypted,
    account_number_last4,
    account_name,
    status,
    provider_status,
    fee_minor,
    failure_reason,
    reserve_ledger_transaction_id,
    completion_ledger_transaction_id,
    release_ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    payout_details_encrypted,
    destination_currency,
    destination_type,
    destination_amount_minor,
    conversion_transfer_id,
    fee_currency,
    conversion_amount_minor,
    conversion_fee_minor,
    conversion_fee_currency;


-- name: RecordPayoutConversionFee :one
UPDATE payouts
SET
    conversion_amount_minor = $2,
    conversion_fee_minor = $3,
    conversion_fee_currency = $4,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = 'processing'
RETURNING
    id,
    user_id,
    provider,
    provider_reference,
    provider_transfer_id,
    client_idempotency_key,
    currency,
    amount_minor,
    corridor,
    account_bank,
    account_number_encrypted,
    account_number_last4,
    account_name,
    status,
    provider_status,
    fee_minor,
    failure_reason,
    reserve_ledger_transaction_id,
    completion_ledger_transaction_id,
    release_ledger_transaction_id,
    completed_at,
    created_at,
    updated_at,
    payout_details_encrypted,
    destination_currency,
    destination_type,
    destination_amount_minor,
    conversion_transfer_id,
    fee_currency,
    conversion_amount_minor,
    conversion_fee_minor,
    conversion_fee_currency;
