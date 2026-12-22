-- Payments Phase 6: gated creator/user payouts via Flutterwave Transfers with
-- ledger reservation, explicit provider fee expense, and release on failure.

CREATE TABLE IF NOT EXISTS payouts (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id UUID NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
  provider TEXT NOT NULL DEFAULT 'flutterwave'
    CHECK (provider IN ('flutterwave')),
  provider_reference TEXT NOT NULL UNIQUE
    CHECK (char_length(provider_reference) BETWEEN 1 AND 128),
  provider_transfer_id TEXT UNIQUE,
  client_idempotency_key TEXT
    CHECK (
      client_idempotency_key IS NULL
      OR char_length(client_idempotency_key) BETWEEN 1 AND 128
    ),
  currency CHAR(3) NOT NULL CHECK (currency IN ('NGN', 'USD')),
  amount_minor BIGINT NOT NULL CHECK (amount_minor > 0),
  corridor TEXT NOT NULL CHECK (char_length(corridor) BETWEEN 1 AND 64),
  account_bank TEXT NOT NULL CHECK (char_length(account_bank) BETWEEN 1 AND 64),
  account_number_encrypted BYTEA NOT NULL
    CHECK (octet_length(account_number_encrypted) > 0),
  account_number_last4 TEXT NOT NULL CHECK (char_length(account_number_last4) = 4),
  account_name TEXT CHECK (account_name IS NULL OR char_length(account_name) <= 128),

  status TEXT NOT NULL DEFAULT 'pending'
    CHECK (status IN ('pending', 'processing', 'paid', 'failed', 'cancelled')),
  provider_status TEXT,
  fee_minor BIGINT NOT NULL DEFAULT 0 CHECK (fee_minor >= 0),
  failure_reason TEXT,

  reserve_ledger_transaction_id UUID REFERENCES ledger_transactions (id) ON DELETE RESTRICT,
  completion_ledger_transaction_id UUID REFERENCES ledger_transactions (id) ON DELETE RESTRICT,
  release_ledger_transaction_id UUID REFERENCES ledger_transactions (id) ON DELETE RESTRICT,
  completed_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,

  CONSTRAINT payouts_paid_fields_check CHECK (
    status <> 'paid'
    OR (
      provider_transfer_id IS NOT NULL
      AND completion_ledger_transaction_id IS NOT NULL
      AND completed_at IS NOT NULL
    )
  )
);

CREATE UNIQUE INDEX IF NOT EXISTS payouts_user_idempotency_key_idx
  ON payouts (user_id, client_idempotency_key)
  WHERE client_idempotency_key IS NOT NULL;

CREATE INDEX IF NOT EXISTS payouts_user_created_idx
  ON payouts (user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS payouts_status_created_idx
  ON payouts (status, created_at DESC);

CREATE OR REPLACE FUNCTION payouts_guard_update()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
  IF NEW.id IS DISTINCT FROM OLD.id
    OR NEW.user_id IS DISTINCT FROM OLD.user_id
    OR NEW.provider IS DISTINCT FROM OLD.provider
    OR NEW.provider_reference IS DISTINCT FROM OLD.provider_reference
    OR NEW.client_idempotency_key IS DISTINCT FROM OLD.client_idempotency_key
    OR NEW.currency IS DISTINCT FROM OLD.currency
    OR NEW.amount_minor IS DISTINCT FROM OLD.amount_minor
    OR NEW.corridor IS DISTINCT FROM OLD.corridor
    OR NEW.account_bank IS DISTINCT FROM OLD.account_bank
    OR NEW.account_number_encrypted IS DISTINCT FROM OLD.account_number_encrypted
    OR NEW.account_number_last4 IS DISTINCT FROM OLD.account_number_last4
    OR NEW.account_name IS DISTINCT FROM OLD.account_name
    OR NEW.created_at IS DISTINCT FROM OLD.created_at
  THEN
    RAISE EXCEPTION 'payout identity is immutable'
      USING ERRCODE = 'restrict_violation';
  END IF;

  IF OLD.status <> NEW.status AND NOT (
    (OLD.status = 'pending' AND NEW.status IN ('processing', 'failed', 'cancelled'))
    OR (OLD.status = 'processing' AND NEW.status IN ('paid', 'failed', 'cancelled'))
  ) THEN
    RAISE EXCEPTION 'payout status transition is not allowed'
      USING ERRCODE = 'restrict_violation';
  END IF;

  IF OLD.provider_transfer_id IS NOT NULL
    AND NEW.provider_transfer_id IS DISTINCT FROM OLD.provider_transfer_id
  THEN
    RAISE EXCEPTION 'payout provider transfer id is immutable'
      USING ERRCODE = 'restrict_violation';
  END IF;

  IF (
      OLD.reserve_ledger_transaction_id IS NOT NULL
      AND NEW.reserve_ledger_transaction_id IS DISTINCT FROM OLD.reserve_ledger_transaction_id
    )
    OR (
      OLD.completion_ledger_transaction_id IS NOT NULL
      AND NEW.completion_ledger_transaction_id IS DISTINCT FROM OLD.completion_ledger_transaction_id
    )
    OR (
      OLD.release_ledger_transaction_id IS NOT NULL
      AND NEW.release_ledger_transaction_id IS DISTINCT FROM OLD.release_ledger_transaction_id
    )
  THEN
    RAISE EXCEPTION 'payout ledger references are immutable'
      USING ERRCODE = 'restrict_violation';
  END IF;

  RETURN NEW;
END;
$$;

CREATE TRIGGER payouts_immutable_fields
BEFORE UPDATE ON payouts
FOR EACH ROW EXECUTE FUNCTION payouts_guard_update();
