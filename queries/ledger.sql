-- name: EnsureLedgerAccount :one
INSERT INTO ledger_accounts (
    account_key,
    account_type,
    currency,
    normal_side,
    owner_user_id,
    wallet_bucket
)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (account_key)
DO UPDATE SET account_key = EXCLUDED.account_key
RETURNING
    id,
    account_key,
    account_type,
    currency,
    normal_side,
    owner_user_id,
    wallet_bucket,
    balance_minor,
    created_at,
    updated_at;

-- name: GetLedgerAccountByID :one
SELECT
    id,
    account_key,
    account_type,
    currency,
    normal_side,
    owner_user_id,
    wallet_bucket,
    balance_minor,
    created_at,
    updated_at
FROM ledger_accounts
WHERE id = $1;

-- name: LockLedgerAccountByID :one
SELECT
    id,
    account_key,
    account_type,
    currency,
    normal_side,
    owner_user_id,
    wallet_bucket,
    balance_minor,
    created_at,
    updated_at
FROM ledger_accounts
WHERE id = $1
FOR UPDATE;

-- name: UpdateLedgerAccountBalance :one
UPDATE ledger_accounts
SET
    balance_minor = balance_minor + $2,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
RETURNING balance_minor;

-- name: EnsureWallet :one
INSERT INTO wallets (
    user_id,
    currency,
    pending_account_id,
    available_account_id
)
VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id)
DO UPDATE SET user_id = wallets.user_id
RETURNING
    id,
    user_id,
    currency,
    pending_account_id,
    available_account_id,
    created_at,
    updated_at;

-- name: GetWalletByUserIDAndCurrency :one
SELECT
    id,
    user_id,
    currency,
    pending_account_id,
    available_account_id,
    created_at,
    updated_at
FROM wallets
WHERE user_id = $1
  AND currency = $2;

-- name: ListWalletSummariesByUserID :many
SELECT
    w.id,
    w.user_id,
    w.currency,
    w.pending_account_id,
    w.available_account_id,
    pending.balance_minor AS pending_balance_minor,
    available.balance_minor AS available_balance_minor,
    w.created_at,
    w.updated_at
FROM wallets w
JOIN ledger_accounts pending ON pending.id = w.pending_account_id
JOIN ledger_accounts available ON available.id = w.available_account_id
WHERE w.user_id = $1
ORDER BY w.currency;

-- name: ListWalletEntriesByUserID :many
WITH entries AS (
    SELECT
        e.id,
        e.transaction_id,
        t.description,
        t.currency,
        a.wallet_bucket,
        e.direction,
        e.amount_minor,
        e.created_at,
        t.idempotency_key,
        t.metadata,
        CASE
            WHEN t.idempotency_key LIKE 'flutterwave:charge:intent:%'
                THEN 'flutterwave:settle:intent:' || COALESCE(t.metadata->>'intent_id', '')
            WHEN t.idempotency_key LIKE 'flutterwave:virtual_account_deposit:%'
                THEN 'flutterwave:settle:deposit:' || COALESCE(t.metadata->>'deposit_id', '')
            ELSE NULL
        END AS settlement_key
    FROM ledger_entries e
    JOIN ledger_accounts a ON a.id = e.account_id
    JOIN ledger_transactions t ON t.id = e.transaction_id
    WHERE a.owner_user_id = $1
      AND a.account_type = 'user_wallet'
      AND t.idempotency_key NOT LIKE 'flutterwave:settle:%'
)
SELECT
    e.id,
    e.transaction_id,
    e.description,
    e.currency,
    CASE
        WHEN e.wallet_bucket = 'pending'
          AND e.direction = 'credit'
          AND e.settlement_key IS NOT NULL
          AND s.id IS NOT NULL
        THEN 'available'
        ELSE e.wallet_bucket
    END::text AS wallet_bucket,
    e.direction,
    e.amount_minor,
    e.created_at,
    e.idempotency_key,
    e.metadata,
    CASE
        WHEN e.settlement_key IS NOT NULL THEN
            CASE WHEN s.id IS NOT NULL THEN 'settled' ELSE 'pending' END
        ELSE 'completed'
    END::text AS status,
    s.id AS settlement_transaction_id,
    s.created_at AS settled_at
FROM entries e
LEFT JOIN ledger_transactions s ON s.idempotency_key = e.settlement_key
ORDER BY e.created_at DESC, e.id DESC
LIMIT $2 OFFSET $3;

-- name: ListWalletEntriesByUserIDAndCurrency :many
WITH entries AS (
    SELECT
        e.id,
        e.transaction_id,
        t.description,
        t.currency,
        a.wallet_bucket,
        e.direction,
        e.amount_minor,
        e.created_at,
        t.idempotency_key,
        t.metadata,
        CASE
            WHEN t.idempotency_key LIKE 'flutterwave:charge:intent:%'
                THEN 'flutterwave:settle:intent:' || COALESCE(t.metadata->>'intent_id', '')
            WHEN t.idempotency_key LIKE 'flutterwave:virtual_account_deposit:%'
                THEN 'flutterwave:settle:deposit:' || COALESCE(t.metadata->>'deposit_id', '')
            ELSE NULL
        END AS settlement_key
    FROM ledger_entries e
    JOIN ledger_accounts a ON a.id = e.account_id
    JOIN ledger_transactions t ON t.id = e.transaction_id
    WHERE a.owner_user_id = $1
      AND a.account_type = 'user_wallet'
      AND t.currency = $2
      AND t.idempotency_key NOT LIKE 'flutterwave:settle:%'
)
SELECT
    e.id,
    e.transaction_id,
    e.description,
    e.currency,
    CASE
        WHEN e.wallet_bucket = 'pending'
          AND e.direction = 'credit'
          AND e.settlement_key IS NOT NULL
          AND s.id IS NOT NULL
        THEN 'available'
        ELSE e.wallet_bucket
    END::text AS wallet_bucket,
    e.direction,
    e.amount_minor,
    e.created_at,
    e.idempotency_key,
    e.metadata,
    CASE
        WHEN e.settlement_key IS NOT NULL THEN
            CASE WHEN s.id IS NOT NULL THEN 'settled' ELSE 'pending' END
        ELSE 'completed'
    END::text AS status,
    s.id AS settlement_transaction_id,
    s.created_at AS settled_at
FROM entries e
LEFT JOIN ledger_transactions s ON s.idempotency_key = e.settlement_key
ORDER BY e.created_at DESC, e.id DESC
LIMIT $3 OFFSET $4;

-- name: InsertLedgerTransaction :one
INSERT INTO ledger_transactions (
    id,
    idempotency_key,
    description,
    currency,
    metadata,
    reverses_transaction_id
)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (idempotency_key) DO NOTHING
RETURNING
    id,
    idempotency_key,
    description,
    currency,
    metadata,
    reverses_transaction_id,
    created_at;

-- name: GetLedgerTransactionByID :one
SELECT
    id,
    idempotency_key,
    description,
    currency,
    metadata,
    reverses_transaction_id,
    created_at
FROM ledger_transactions
WHERE id = $1;

-- name: GetLedgerTransactionByIdempotencyKey :one
SELECT
    id,
    idempotency_key,
    description,
    currency,
    metadata,
    reverses_transaction_id,
    created_at
FROM ledger_transactions
WHERE idempotency_key = $1;

-- name: GetLedgerTransactionByReversesID :one
SELECT
    id,
    idempotency_key,
    description,
    currency,
    metadata,
    reverses_transaction_id,
    created_at
FROM ledger_transactions
WHERE reverses_transaction_id = $1;

-- name: InsertLedgerEntry :exec
INSERT INTO ledger_entries (
    id,
    transaction_id,
    account_id,
    currency,
    direction,
    amount_minor
)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: ListLedgerEntriesByTransactionID :many
SELECT
    id,
    transaction_id,
    account_id,
    currency,
    direction,
    amount_minor,
    created_at
FROM ledger_entries
WHERE transaction_id = $1
ORDER BY created_at, id;
