-- Payments foundation: an authoritative double-entry ledger and one wallet per
-- user per currency (NGN and USD at launch). Amounts are always integer minor
-- units. Ledger entries and transactions are immutable; corrections are posted
-- as new transactions (reversals).

CREATE TABLE IF NOT EXISTS ledger_accounts (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  account_key TEXT NOT NULL UNIQUE,
  account_type TEXT NOT NULL
    CHECK (account_type IN (
      'user_wallet',
      'provider_clearing',
      'campaign_reserve',
      'creator_payable',
      'payout_pending',
      'platform_revenue',
      'provider_fee_expense',
      'refund_payable'
    )),
  currency CHAR(3) NOT NULL
    CHECK (char_length(currency) = 3 AND currency = upper(currency)),
  normal_side TEXT NOT NULL
    CHECK (normal_side IN ('debit', 'credit')),
  owner_user_id UUID REFERENCES users (id) ON DELETE RESTRICT,
  -- Only user wallet accounts are bucketed into pending/available.
  wallet_bucket TEXT CHECK (wallet_bucket IN ('pending', 'available')),

  -- Signed in the account's normal direction and never allowed to go negative.
  balance_minor BIGINT NOT NULL DEFAULT 0 CHECK (balance_minor >= 0),

  created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,

  CONSTRAINT ledger_accounts_normal_side_mapping_check CHECK (
    (account_type IN ('provider_clearing', 'provider_fee_expense') AND normal_side = 'debit')
    OR
    (account_type NOT IN ('provider_clearing', 'provider_fee_expense') AND normal_side = 'credit')
  ),
  CONSTRAINT ledger_accounts_user_wallet_check CHECK (
    (account_type = 'user_wallet' AND owner_user_id IS NOT NULL AND wallet_bucket IS NOT NULL)
    OR
    (account_type <> 'user_wallet' AND wallet_bucket IS NULL)
  ),
  CONSTRAINT ledger_accounts_id_currency_key UNIQUE (id, currency)
);

CREATE INDEX IF NOT EXISTS ledger_accounts_owner_user_idx
  ON ledger_accounts (owner_user_id)
  WHERE owner_user_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS ledger_accounts_type_currency_idx
  ON ledger_accounts (account_type, currency);

CREATE TABLE IF NOT EXISTS ledger_transactions (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  idempotency_key TEXT NOT NULL UNIQUE
    CHECK (char_length(idempotency_key) > 0),
  description TEXT NOT NULL DEFAULT '',
  currency CHAR(3) NOT NULL
    CHECK (char_length(currency) = 3 AND currency = upper(currency)),
  metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
  -- A reversal points at the transaction it reverses. Unique so a transaction
  -- can be reversed at most once.
  reverses_transaction_id UUID UNIQUE
    REFERENCES ledger_transactions (id) ON DELETE RESTRICT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,

  CONSTRAINT ledger_transactions_id_currency_key UNIQUE (id, currency)
);

CREATE TABLE IF NOT EXISTS ledger_entries (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  transaction_id UUID NOT NULL,
  account_id UUID NOT NULL,
  currency CHAR(3) NOT NULL,
  direction TEXT NOT NULL CHECK (direction IN ('debit', 'credit')),
  amount_minor BIGINT NOT NULL CHECK (amount_minor > 0),
  created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,

  FOREIGN KEY (transaction_id, currency)
    REFERENCES ledger_transactions (id, currency) ON DELETE RESTRICT,
  FOREIGN KEY (account_id, currency)
    REFERENCES ledger_accounts (id, currency) ON DELETE RESTRICT
);

CREATE INDEX IF NOT EXISTS ledger_entries_transaction_idx
  ON ledger_entries (transaction_id);

CREATE INDEX IF NOT EXISTS ledger_entries_account_created_idx
  ON ledger_entries (account_id, created_at DESC);

CREATE TABLE IF NOT EXISTS wallets (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  currency CHAR(3) NOT NULL
    CHECK (char_length(currency) = 3 AND currency = upper(currency)),
  pending_account_id UUID NOT NULL,
  available_account_id UUID NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,

  CONSTRAINT wallets_user_currency_key UNIQUE (user_id, currency),
  CONSTRAINT wallets_distinct_accounts_check
    CHECK (pending_account_id <> available_account_id),
  FOREIGN KEY (pending_account_id, currency)
    REFERENCES ledger_accounts (id, currency) ON DELETE RESTRICT,
  FOREIGN KEY (available_account_id, currency)
    REFERENCES ledger_accounts (id, currency) ON DELETE RESTRICT
);

CREATE INDEX IF NOT EXISTS wallets_user_idx ON wallets (user_id);

-- Account identities and chart placement are immutable. Only balance_minor
-- (and updated_at) may change, and only through a balanced posting.
CREATE OR REPLACE FUNCTION ledger_accounts_guard_update()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
  IF NEW.id IS DISTINCT FROM OLD.id
    OR NEW.account_key IS DISTINCT FROM OLD.account_key
    OR NEW.account_type IS DISTINCT FROM OLD.account_type
    OR NEW.currency IS DISTINCT FROM OLD.currency
    OR NEW.normal_side IS DISTINCT FROM OLD.normal_side
    OR NEW.owner_user_id IS DISTINCT FROM OLD.owner_user_id
    OR NEW.wallet_bucket IS DISTINCT FROM OLD.wallet_bucket
    OR NEW.created_at IS DISTINCT FROM OLD.created_at
  THEN
    RAISE EXCEPTION 'ledger account identity is immutable' USING ERRCODE = 'restrict_violation';
  END IF;
  RETURN NEW;
END;
$$;

CREATE TRIGGER ledger_accounts_immutable_fields
BEFORE UPDATE ON ledger_accounts
FOR EACH ROW EXECUTE FUNCTION ledger_accounts_guard_update();

-- Ledger transactions and entries are append-only. Reversals create new rows.
CREATE OR REPLACE FUNCTION ledger_forbid_mutation()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
  RAISE EXCEPTION 'ledger records are immutable' USING ERRCODE = 'restrict_violation';
END;
$$;

CREATE TRIGGER ledger_transactions_immutable
BEFORE UPDATE OR DELETE ON ledger_transactions
FOR EACH ROW EXECUTE FUNCTION ledger_forbid_mutation();

CREATE TRIGGER ledger_entries_immutable
BEFORE UPDATE OR DELETE ON ledger_entries
FOR EACH ROW EXECUTE FUNCTION ledger_forbid_mutation();

-- Every transaction must have at least two entries and balance in its
-- currency. Checked at commit so the transaction and its entries can be
-- inserted across several statements inside one database transaction.
CREATE OR REPLACE FUNCTION ledger_check_transaction_balanced()
RETURNS trigger
LANGUAGE plpgsql
AS $$
DECLARE
  entry_count INTEGER;
  debit_total BIGINT;
  credit_total BIGINT;
BEGIN
  SELECT
    COUNT(*),
    COALESCE(SUM(CASE WHEN direction = 'debit' THEN amount_minor ELSE 0 END), 0),
    COALESCE(SUM(CASE WHEN direction = 'credit' THEN amount_minor ELSE 0 END), 0)
  INTO entry_count, debit_total, credit_total
  FROM ledger_entries
  WHERE transaction_id = NEW.id;

  IF entry_count < 2 THEN
    RAISE EXCEPTION 'ledger transaction % must have at least two entries', NEW.id
      USING ERRCODE = 'check_violation';
  END IF;

  IF debit_total <> credit_total THEN
    RAISE EXCEPTION 'ledger transaction % is unbalanced (debit %, credit %)',
      NEW.id, debit_total, credit_total
      USING ERRCODE = 'check_violation';
  END IF;

  RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER ledger_transactions_balanced
AFTER INSERT ON ledger_transactions
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION ledger_check_transaction_balanced();
