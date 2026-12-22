-- Payment intents (Phase 2, extended by Phase 4 checkout state).

-- name: CreatePaymentIntent :one
INSERT INTO payment_intents (
    id,
    user_id,
    provider,
    tx_ref,
    currency,
    amount_minor,
    client_idempotency_key
)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING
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
    checkout_last_error;

-- name: GetPaymentIntentByID :one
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
WHERE id = $1;

-- name: GetPaymentIntentByTxRef :one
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
WHERE tx_ref = $1;

-- name: GetPaymentIntentByUserAndIdempotencyKey :one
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
WHERE user_id = $1
  AND client_idempotency_key = $2;

-- name: MarkPaymentIntentSucceeded :one
UPDATE payment_intents
SET
    status = 'succeeded',
    provider_transaction_id = $2,
    provider_status = $3,
    failure_reason = NULL,
    succeeded_at = CURRENT_TIMESTAMP,
    checkout_initializing_at = NULL,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status IN ('pending', 'processing')
RETURNING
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
    checkout_last_error;

-- name: MarkPaymentIntentFailed :execrows
UPDATE payment_intents
SET
    status = 'failed',
    provider_transaction_id = COALESCE(provider_transaction_id, $2),
    provider_status = $3,
    failure_reason = $4,
    checkout_initializing_at = NULL,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status IN ('pending', 'processing')
  AND (
    provider_transaction_id IS NULL
    OR provider_transaction_id = $2
  );

-- Checkout initialization (Phase 4).

-- name: ClaimPaymentIntentCheckoutInitialization :one
UPDATE payment_intents
SET
    checkout_initializing_at = CURRENT_TIMESTAMP,
    checkout_last_error = NULL,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND checkout_url IS NULL
  AND status IN ('pending', 'processing')
  AND (
    checkout_initializing_at IS NULL
    OR checkout_initializing_at < CURRENT_TIMESTAMP - INTERVAL '2 minutes'
  )
RETURNING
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
    checkout_last_error;

-- name: MarkPaymentIntentCheckoutInitialized :one
UPDATE payment_intents
SET
    checkout_url = $2,
    checkout_initialized_at = CURRENT_TIMESTAMP,
    checkout_initializing_at = NULL,
    checkout_last_error = NULL,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND checkout_url IS NULL
  AND status IN ('pending', 'processing')
RETURNING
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
    checkout_last_error;

-- name: MarkPaymentIntentCheckoutInitializationFailed :execrows
UPDATE payment_intents
SET
    checkout_initializing_at = NULL,
    checkout_last_error = $2,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND checkout_url IS NULL;

-- Flutterwave webhook deliveries.

-- name: CreateFlutterwaveWebhookEvent :one
INSERT INTO flutterwave_webhook_events (
    id,
    payload_hash,
    event_type,
    provider_tx_ref,
    provider_transaction_id,
    payload,
    status,
    outcome,
    processed_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (payload_hash) DO NOTHING
RETURNING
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
    updated_at;

-- name: GetFlutterwaveWebhookEventByID :one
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
WHERE id = $1;

-- name: GetFlutterwaveWebhookEventByPayloadHash :one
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
WHERE payload_hash = $1;

-- name: ClaimFlutterwaveWebhookEvent :one
UPDATE flutterwave_webhook_events
SET
    status = 'processing',
    attempts = attempts + 1,
    last_error = NULL,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND (
    status IN ('received', 'failed')
    OR (
      status = 'processing'
      AND updated_at < CURRENT_TIMESTAMP - INTERVAL '10 minutes'
    )
  )
RETURNING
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
    updated_at;

-- name: CompleteFlutterwaveWebhookEvent :execrows
UPDATE flutterwave_webhook_events
SET
    status = $2,
    outcome = $3,
    last_error = NULL,
    processed_at = CURRENT_TIMESTAMP,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = 'processing';

-- name: FailFlutterwaveWebhookEvent :execrows
UPDATE flutterwave_webhook_events
SET
    status = 'failed',
    outcome = $2,
    last_error = $3,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = 'processing';

-- name: ListPaymentIntentsByUser :many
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
WHERE user_id = $1
ORDER BY created_at DESC, id DESC
LIMIT $2 OFFSET $3;
