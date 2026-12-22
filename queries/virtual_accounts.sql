-- NGN static virtual accounts and deposits (Phase 3).

-- name: ClaimFlutterwaveVirtualAccount :one
INSERT INTO flutterwave_virtual_accounts (
    id,
    user_id,
    provider,
    currency,
    tx_ref,
    status,
    identity_type,
    identity_encrypted
)
VALUES ($1, $2, 'flutterwave', 'NGN', $3, 'provisioning', $4, $5)
ON CONFLICT (user_id) DO UPDATE
SET
    status = 'provisioning',
    identity_type = EXCLUDED.identity_type,
    identity_encrypted = EXCLUDED.identity_encrypted,
    last_error = NULL,
    updated_at = CURRENT_TIMESTAMP
WHERE flutterwave_virtual_accounts.status = 'failed'
   OR (
     flutterwave_virtual_accounts.status = 'provisioning'
     AND flutterwave_virtual_accounts.updated_at < CURRENT_TIMESTAMP - INTERVAL '2 minutes'
   )
RETURNING
    id,
    user_id,
    provider,
    currency,
    tx_ref,
    status,
    identity_type,
    identity_encrypted,
    account_number,
    bank_name,
    order_ref,
    flw_ref,
    last_error,
    provisioned_at,
    created_at,
    updated_at;

-- name: GetFlutterwaveVirtualAccountByUserID :one
SELECT
    id,
    user_id,
    provider,
    currency,
    tx_ref,
    status,
    identity_type,
    identity_encrypted,
    account_number,
    bank_name,
    order_ref,
    flw_ref,
    last_error,
    provisioned_at,
    created_at,
    updated_at
FROM flutterwave_virtual_accounts
WHERE user_id = $1;

-- name: GetFlutterwaveVirtualAccountByTxRef :one
SELECT
    id,
    user_id,
    provider,
    currency,
    tx_ref,
    status,
    identity_type,
    identity_encrypted,
    account_number,
    bank_name,
    order_ref,
    flw_ref,
    last_error,
    provisioned_at,
    created_at,
    updated_at
FROM flutterwave_virtual_accounts
WHERE tx_ref = $1;

-- name: MarkFlutterwaveVirtualAccountActive :one
UPDATE flutterwave_virtual_accounts
SET
    status = 'active',
    account_number = $2,
    bank_name = $3,
    order_ref = $4,
    flw_ref = $5,
    last_error = NULL,
    provisioned_at = CURRENT_TIMESTAMP,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = 'provisioning'
RETURNING
    id,
    user_id,
    provider,
    currency,
    tx_ref,
    status,
    identity_type,
    identity_encrypted,
    account_number,
    bank_name,
    order_ref,
    flw_ref,
    last_error,
    provisioned_at,
    created_at,
    updated_at;

-- name: MarkFlutterwaveVirtualAccountFailed :execrows
UPDATE flutterwave_virtual_accounts
SET
    status = 'failed',
    last_error = $2,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = 'provisioning';

-- Deposits.

-- name: CreateFlutterwaveVirtualAccountDeposit :one
INSERT INTO flutterwave_virtual_account_deposits (
    id,
    virtual_account_id,
    user_id,
    provider,
    provider_transaction_id,
    provider_reference,
    tx_ref,
    currency,
    amount_minor,
    status
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'pending')
ON CONFLICT (provider, provider_transaction_id) DO NOTHING
RETURNING
    id,
    virtual_account_id,
    user_id,
    provider,
    provider_transaction_id,
    provider_reference,
    tx_ref,
    currency,
    amount_minor,
    status,
    ledger_transaction_id,
    failure_reason,
    succeeded_at,
    created_at,
    updated_at;

-- name: GetFlutterwaveVirtualAccountDepositByProviderTransaction :one
SELECT
    id,
    virtual_account_id,
    user_id,
    provider,
    provider_transaction_id,
    provider_reference,
    tx_ref,
    currency,
    amount_minor,
    status,
    ledger_transaction_id,
    failure_reason,
    succeeded_at,
    created_at,
    updated_at
FROM flutterwave_virtual_account_deposits
WHERE provider = $1
  AND provider_transaction_id = $2;

-- name: MarkFlutterwaveVirtualAccountDepositSucceeded :one
UPDATE flutterwave_virtual_account_deposits
SET
    status = 'succeeded',
    ledger_transaction_id = $2,
    failure_reason = NULL,
    succeeded_at = CURRENT_TIMESTAMP,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
RETURNING
    id,
    virtual_account_id,
    user_id,
    provider,
    provider_transaction_id,
    provider_reference,
    tx_ref,
    currency,
    amount_minor,
    status,
    ledger_transaction_id,
    failure_reason,
    succeeded_at,
    created_at,
    updated_at;

-- name: MarkFlutterwaveVirtualAccountDepositFailed :execrows
UPDATE flutterwave_virtual_account_deposits
SET
    status = 'failed',
    failure_reason = $2,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status <> 'succeeded';

-- name: ListFlutterwaveVirtualAccountDepositsByUser :many
SELECT
    id,
    virtual_account_id,
    user_id,
    provider,
    provider_transaction_id,
    provider_reference,
    tx_ref,
    currency,
    amount_minor,
    status,
    ledger_transaction_id,
    failure_reason,
    succeeded_at,
    created_at,
    updated_at
FROM flutterwave_virtual_account_deposits
WHERE user_id = $1
ORDER BY created_at DESC, id DESC
LIMIT $2 OFFSET $3;
