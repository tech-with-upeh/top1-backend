-- Payments Phase 3: NGN static virtual accounts and verified bank-transfer
-- deposits.
--
-- A user gets at most one active NGN static virtual account. The BVN or NIN
-- collected to provision it is encrypted at rest and never returned to
-- clients. Static virtual accounts are reusable, so every incoming transfer is
-- recorded as its own deposit keyed by the verified Flutterwave transaction id
-- instead of reusing a single payment intent.

CREATE TABLE IF NOT EXISTS flutterwave_virtual_accounts (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id UUID NOT NULL UNIQUE REFERENCES users (id) ON DELETE RESTRICT,
  provider TEXT NOT NULL DEFAULT 'flutterwave'
    CHECK (provider IN ('flutterwave')),
  currency CHAR(3) NOT NULL DEFAULT 'NGN'
    CHECK (currency IN ('NGN')),
  tx_ref TEXT NOT NULL UNIQUE
    CHECK (char_length(tx_ref) BETWEEN 1 AND 128),

  status TEXT NOT NULL DEFAULT 'provisioning'
    CHECK (status IN ('provisioning', 'active', 'failed')),
  identity_type TEXT NOT NULL
    CHECK (identity_type IN ('bvn', 'nin')),
  identity_encrypted BYTEA NOT NULL
    CHECK (octet_length(identity_encrypted) > 0),

  account_number TEXT
    CHECK (account_number IS NULL OR char_length(account_number) BETWEEN 1 AND 64),
  bank_name TEXT
    CHECK (bank_name IS NULL OR char_length(bank_name) BETWEEN 1 AND 128),
  order_ref TEXT UNIQUE,
  flw_ref TEXT,
  last_error TEXT,
  provisioned_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,

  CONSTRAINT flutterwave_virtual_accounts_active_fields_check CHECK (
    (
      status = 'active'
      AND account_number IS NOT NULL
      AND bank_name IS NOT NULL
      AND provisioned_at IS NOT NULL
    )
    OR status <> 'active'
  )
);

CREATE INDEX IF NOT EXISTS flutterwave_virtual_accounts_status_idx
  ON flutterwave_virtual_accounts (status);

CREATE TABLE IF NOT EXISTS flutterwave_virtual_account_deposits (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  virtual_account_id UUID NOT NULL
    REFERENCES flutterwave_virtual_accounts (id) ON DELETE RESTRICT,
  user_id UUID NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
  provider TEXT NOT NULL DEFAULT 'flutterwave'
    CHECK (provider IN ('flutterwave')),
  provider_transaction_id TEXT NOT NULL
    CHECK (char_length(provider_transaction_id) BETWEEN 1 AND 128),
  provider_reference TEXT,
  tx_ref TEXT NOT NULL
    CHECK (char_length(tx_ref) BETWEEN 1 AND 128),
  currency CHAR(3) NOT NULL
    CHECK (currency IN ('NGN')),
  amount_minor BIGINT NOT NULL CHECK (amount_minor > 0),

  status TEXT NOT NULL DEFAULT 'pending'
    CHECK (status IN ('pending', 'succeeded', 'failed')),
  ledger_transaction_id UUID REFERENCES ledger_transactions (id) ON DELETE RESTRICT,
  failure_reason TEXT,
  succeeded_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,

  CONSTRAINT flutterwave_virtual_account_deposits_provider_tx_key
    UNIQUE (provider, provider_transaction_id),
  CONSTRAINT flutterwave_virtual_account_deposits_succeeded_fields_check CHECK (
    (
      status = 'succeeded'
      AND ledger_transaction_id IS NOT NULL
      AND succeeded_at IS NOT NULL
    )
    OR status <> 'succeeded'
  )
);

CREATE INDEX IF NOT EXISTS flutterwave_virtual_account_deposits_user_created_idx
  ON flutterwave_virtual_account_deposits (user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS flutterwave_virtual_account_deposits_account_created_idx
  ON flutterwave_virtual_account_deposits (virtual_account_id, created_at DESC);

CREATE INDEX IF NOT EXISTS flutterwave_virtual_account_deposits_status_idx
  ON flutterwave_virtual_account_deposits (status);

-- Account ownership, currency and provider reference are immutable. Identity
-- ciphertext can be replaced only while a failed/stale provisioning attempt is
-- retried; once active, the account details and identity are immutable.
CREATE OR REPLACE FUNCTION flutterwave_virtual_accounts_guard_update()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
  IF NEW.id IS DISTINCT FROM OLD.id
    OR NEW.user_id IS DISTINCT FROM OLD.user_id
    OR NEW.provider IS DISTINCT FROM OLD.provider
    OR NEW.currency IS DISTINCT FROM OLD.currency
    OR NEW.tx_ref IS DISTINCT FROM OLD.tx_ref
    OR NEW.created_at IS DISTINCT FROM OLD.created_at
  THEN
    RAISE EXCEPTION 'flutterwave virtual account identity is immutable'
      USING ERRCODE = 'restrict_violation';
  END IF;

  IF OLD.status = 'active' AND (
    NEW.status IS DISTINCT FROM OLD.status
    OR NEW.identity_type IS DISTINCT FROM OLD.identity_type
    OR NEW.identity_encrypted IS DISTINCT FROM OLD.identity_encrypted
    OR NEW.account_number IS DISTINCT FROM OLD.account_number
    OR NEW.bank_name IS DISTINCT FROM OLD.bank_name
    OR NEW.order_ref IS DISTINCT FROM OLD.order_ref
    OR NEW.flw_ref IS DISTINCT FROM OLD.flw_ref
    OR NEW.provisioned_at IS DISTINCT FROM OLD.provisioned_at
  ) THEN
    RAISE EXCEPTION 'active flutterwave virtual account is immutable'
      USING ERRCODE = 'restrict_violation';
  END IF;

  RETURN NEW;
END;
$$;

CREATE TRIGGER flutterwave_virtual_accounts_immutable_fields
BEFORE UPDATE ON flutterwave_virtual_accounts
FOR EACH ROW EXECUTE FUNCTION flutterwave_virtual_accounts_guard_update();

-- Deposit ownership, transaction identity and amount are immutable. Only the
-- posting state, ledger reference and failure details may change.
CREATE OR REPLACE FUNCTION flutterwave_virtual_account_deposits_guard_update()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
  IF NEW.id IS DISTINCT FROM OLD.id
    OR NEW.virtual_account_id IS DISTINCT FROM OLD.virtual_account_id
    OR NEW.user_id IS DISTINCT FROM OLD.user_id
    OR NEW.provider IS DISTINCT FROM OLD.provider
    OR NEW.provider_transaction_id IS DISTINCT FROM OLD.provider_transaction_id
    OR NEW.provider_reference IS DISTINCT FROM OLD.provider_reference
    OR NEW.tx_ref IS DISTINCT FROM OLD.tx_ref
    OR NEW.currency IS DISTINCT FROM OLD.currency
    OR NEW.amount_minor IS DISTINCT FROM OLD.amount_minor
    OR NEW.created_at IS DISTINCT FROM OLD.created_at
  THEN
    RAISE EXCEPTION 'flutterwave virtual account deposit identity is immutable'
      USING ERRCODE = 'restrict_violation';
  END IF;

  RETURN NEW;
END;
$$;

CREATE TRIGGER flutterwave_virtual_account_deposits_immutable_fields
BEFORE UPDATE ON flutterwave_virtual_account_deposits
FOR EACH ROW EXECUTE FUNCTION flutterwave_virtual_account_deposits_guard_update();
