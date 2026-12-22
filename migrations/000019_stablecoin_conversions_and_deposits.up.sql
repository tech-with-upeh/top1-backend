-- Payments Phase 8: USDT/USDC crypto deposits, fiat<->stablecoin conversions,
-- and payout destination/conversion legs.

CREATE TABLE IF NOT EXISTS wallet_conversions (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id UUID NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
  provider TEXT NOT NULL DEFAULT 'flutterwave' CHECK (provider IN ('flutterwave')),
  provider_reference TEXT NOT NULL UNIQUE
    CHECK (char_length(provider_reference) BETWEEN 1 AND 128),
  provider_transfer_id TEXT UNIQUE,
  source_currency VARCHAR(16) NOT NULL
    CHECK (source_currency = upper(source_currency) AND char_length(source_currency) BETWEEN 3 AND 16),
  destination_currency VARCHAR(16) NOT NULL
    CHECK (destination_currency = upper(destination_currency) AND char_length(destination_currency) BETWEEN 3 AND 16),
  source_amount_minor BIGINT NOT NULL CHECK (source_amount_minor > 0),
  destination_amount_minor BIGINT NOT NULL CHECK (destination_amount_minor > 0),
  status TEXT NOT NULL DEFAULT 'pending'
    CHECK (status IN ('pending', 'processing', 'completed', 'failed')),
  failure_reason TEXT,
  ledger_transaction_id UUID REFERENCES ledger_transactions (id) ON DELETE RESTRICT,
  completed_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS wallet_conversions_user_created_idx
  ON wallet_conversions (user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS wallet_conversions_status_idx
  ON wallet_conversions (status);

CREATE TABLE IF NOT EXISTS crypto_deposits (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id UUID NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
  provider TEXT NOT NULL DEFAULT 'flutterwave' CHECK (provider IN ('flutterwave')),
  coin VARCHAR(16) NOT NULL CHECK (coin IN ('USDT', 'USDC')),
  network TEXT NOT NULL CHECK (char_length(network) BETWEEN 1 AND 64),
  tx_hash TEXT NOT NULL CHECK (char_length(tx_hash) BETWEEN 8 AND 160),
  address TEXT NOT NULL DEFAULT '' CHECK (char_length(address) <= 160),
  amount_minor BIGINT NOT NULL CHECK (amount_minor > 0),
  status TEXT NOT NULL DEFAULT 'pending'
    CHECK (status IN ('pending', 'credited', 'failed')),
  conversion_id UUID REFERENCES wallet_conversions (id) ON DELETE RESTRICT,
  ledger_transaction_id UUID REFERENCES ledger_transactions (id) ON DELETE RESTRICT,
  failure_reason TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  CONSTRAINT crypto_deposits_tx_unique UNIQUE (provider, coin, network, tx_hash),
  CONSTRAINT crypto_deposits_credited_fields_check CHECK (
    status <> 'credited'
    OR (conversion_id IS NOT NULL OR ledger_transaction_id IS NOT NULL)
  )
);

CREATE INDEX IF NOT EXISTS crypto_deposits_user_created_idx
  ON crypto_deposits (user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS crypto_deposits_status_idx
  ON crypto_deposits (status);

ALTER TABLE payouts
  ADD COLUMN IF NOT EXISTS destination_currency VARCHAR(16)
    CHECK (destination_currency IS NULL OR (destination_currency = upper(destination_currency) AND char_length(destination_currency) BETWEEN 3 AND 16)),
  ADD COLUMN IF NOT EXISTS destination_type TEXT NOT NULL DEFAULT 'bank'
    CHECK (destination_type IN ('bank', 'crypto')),
  ADD COLUMN IF NOT EXISTS destination_amount_minor BIGINT
    CHECK (destination_amount_minor IS NULL OR destination_amount_minor > 0),
  ADD COLUMN IF NOT EXISTS conversion_transfer_id TEXT UNIQUE;

UPDATE payouts SET destination_currency = currency WHERE destination_currency IS NULL;
ALTER TABLE payouts ALTER COLUMN destination_currency SET NOT NULL;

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
    OR NEW.payout_details_encrypted IS DISTINCT FROM OLD.payout_details_encrypted
    OR NEW.destination_currency IS DISTINCT FROM OLD.destination_currency
    OR NEW.destination_type IS DISTINCT FROM OLD.destination_type
    OR NEW.destination_amount_minor IS DISTINCT FROM OLD.destination_amount_minor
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

  IF OLD.conversion_transfer_id IS NOT NULL
    AND NEW.conversion_transfer_id IS DISTINCT FROM OLD.conversion_transfer_id
  THEN
    RAISE EXCEPTION 'payout conversion transfer id is immutable'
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
