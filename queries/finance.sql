-- Finance operations / admin reporting (Phase 7).

-- name: ListPaymentIntentsAdmin :many
SELECT
    id,
    user_id,
    provider,
    tx_ref,
    currency,
    amount_minor,
    status,
    provider_transaction_id,
    provider_status,
    failure_reason,
    succeeded_at,
    created_at,
    updated_at,
    client_idempotency_key,
    checkout_url,
    checkout_initializing_at,
    checkout_initialized_at,
    checkout_last_error
FROM payment_intents
WHERE ($1 = '' OR status = $1)
ORDER BY created_at DESC
LIMIT $2 OFFSET $3;

-- name: ListFlutterwaveWebhookEventsAdmin :many
SELECT
    id,
    payload_hash,
    event_type,
    provider_tx_ref,
    provider_transaction_id,
    payload,
    status,
    outcome,
    attempts,
    last_error,
    received_at,
    processed_at,
    updated_at
FROM flutterwave_webhook_events
WHERE ($1 = '' OR status = $1)
ORDER BY received_at DESC
LIMIT $2 OFFSET $3;

-- name: CountPaymentIntentsByStatus :many
SELECT status, COUNT(*)::bigint AS count
FROM payment_intents
GROUP BY status
ORDER BY status;

-- name: CountFlutterwaveWebhookEventsByStatus :many
SELECT status, COUNT(*)::bigint AS count
FROM flutterwave_webhook_events
GROUP BY status
ORDER BY status;

-- name: CountPayoutsByStatus :many
SELECT status, COUNT(*)::bigint AS count
FROM payouts
GROUP BY status
ORDER BY status;

-- name: ListLedgerAccountBalances :many
SELECT
    account_type,
    currency,
    COUNT(*)::bigint AS account_count,
    COALESCE(SUM(balance_minor), 0)::bigint AS total_balance_minor
FROM ledger_accounts
GROUP BY account_type, currency
ORDER BY currency, account_type;
