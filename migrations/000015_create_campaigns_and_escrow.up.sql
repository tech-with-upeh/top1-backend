-- Payments Phase 5: campaign budgets held in ledger-backed escrow and awards
-- released to creator available wallets.

CREATE TABLE IF NOT EXISTS campaigns (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  owner_user_id UUID NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
  title TEXT NOT NULL CHECK (char_length(title) BETWEEN 1 AND 200),
  description TEXT NOT NULL DEFAULT '' CHECK (char_length(description) <= 4000),
  currency CHAR(3) NOT NULL CHECK (currency IN ('NGN', 'USD')),
  budget_minor BIGINT NOT NULL CHECK (budget_minor BETWEEN 100 AND 1000000000),
  status TEXT NOT NULL DEFAULT 'draft'
    CHECK (status IN ('draft', 'active', 'refund_pending', 'closed')),
  funded_minor BIGINT NOT NULL DEFAULT 0 CHECK (funded_minor >= 0),
  allocated_minor BIGINT NOT NULL DEFAULT 0 CHECK (allocated_minor >= 0),
  refunded_minor BIGINT NOT NULL DEFAULT 0 CHECK (refunded_minor >= 0),
  created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,

  CONSTRAINT campaigns_amounts_check CHECK (
    funded_minor <= budget_minor
    AND allocated_minor <= funded_minor
    AND refunded_minor <= funded_minor
    AND allocated_minor + refunded_minor <= funded_minor
  ),
  CONSTRAINT campaigns_state_amounts_check CHECK (
    (
      status = 'draft'
      AND funded_minor = 0
      AND allocated_minor = 0
      AND refunded_minor = 0
    )
    OR (
      status = 'active'
      AND funded_minor = budget_minor
      AND allocated_minor + refunded_minor <= funded_minor
    )
    OR (
      status = 'refund_pending'
      AND funded_minor = budget_minor
      AND refunded_minor = funded_minor - allocated_minor
    )
    OR (
      status = 'closed'
      AND (
        (
          funded_minor = 0
          AND allocated_minor = 0
          AND refunded_minor = 0
        )
        OR (
          funded_minor = budget_minor
          AND refunded_minor = funded_minor - allocated_minor
        )
      )
    )
  )
);

CREATE INDEX IF NOT EXISTS campaigns_owner_created_idx
  ON campaigns (owner_user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS campaigns_status_idx
  ON campaigns (status);

CREATE TABLE IF NOT EXISTS campaign_awards (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  campaign_id UUID NOT NULL REFERENCES campaigns (id) ON DELETE RESTRICT,
  creator_user_id UUID NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
  currency CHAR(3) NOT NULL CHECK (currency IN ('NGN', 'USD')),
  amount_minor BIGINT NOT NULL CHECK (amount_minor > 0),
  status TEXT NOT NULL DEFAULT 'pending'
    CHECK (status IN ('pending', 'released', 'failed')),
  idempotency_key TEXT
    CHECK (
      idempotency_key IS NULL
      OR char_length(idempotency_key) BETWEEN 1 AND 128
    ),
  ledger_transaction_id UUID REFERENCES ledger_transactions (id) ON DELETE RESTRICT,
  failure_reason TEXT,
  released_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,

  CONSTRAINT campaign_awards_released_fields_check CHECK (
    (
      status = 'released'
      AND ledger_transaction_id IS NOT NULL
      AND released_at IS NOT NULL
    )
    OR status <> 'released'
  )
);

CREATE UNIQUE INDEX IF NOT EXISTS campaign_awards_campaign_idempotency_idx
  ON campaign_awards (campaign_id, idempotency_key)
  WHERE idempotency_key IS NOT NULL;

CREATE INDEX IF NOT EXISTS campaign_awards_campaign_created_idx
  ON campaign_awards (campaign_id, created_at DESC);

CREATE INDEX IF NOT EXISTS campaign_awards_creator_created_idx
  ON campaign_awards (creator_user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS campaign_awards_pending_idx
  ON campaign_awards (campaign_id)
  WHERE status = 'pending';

-- Campaign identity and budget are immutable; status only advances through the
-- funding/refund lifecycle; funded/refunded amounts are write-once.
CREATE OR REPLACE FUNCTION campaigns_guard_update()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
  IF NEW.id IS DISTINCT FROM OLD.id
    OR NEW.owner_user_id IS DISTINCT FROM OLD.owner_user_id
    OR NEW.title IS DISTINCT FROM OLD.title
    OR NEW.description IS DISTINCT FROM OLD.description
    OR NEW.currency IS DISTINCT FROM OLD.currency
    OR NEW.budget_minor IS DISTINCT FROM OLD.budget_minor
    OR NEW.created_at IS DISTINCT FROM OLD.created_at
  THEN
    RAISE EXCEPTION 'campaign identity is immutable'
      USING ERRCODE = 'restrict_violation';
  END IF;

  IF OLD.status <> NEW.status AND NOT (
    (OLD.status = 'draft' AND NEW.status IN ('active', 'closed'))
    OR (OLD.status = 'active' AND NEW.status = 'refund_pending')
    OR (OLD.status = 'refund_pending' AND NEW.status = 'closed')
  ) THEN
    RAISE EXCEPTION 'campaign status transition is not allowed'
      USING ERRCODE = 'restrict_violation';
  END IF;

  IF OLD.funded_minor <> 0 AND NEW.funded_minor IS DISTINCT FROM OLD.funded_minor THEN
    RAISE EXCEPTION 'campaign funded amount is immutable'
      USING ERRCODE = 'restrict_violation';
  END IF;

  IF OLD.refunded_minor <> 0 AND NEW.refunded_minor IS DISTINCT FROM OLD.refunded_minor THEN
    RAISE EXCEPTION 'campaign refunded amount is immutable'
      USING ERRCODE = 'restrict_violation';
  END IF;

  RETURN NEW;
END;
$$;

CREATE TRIGGER campaigns_immutable_fields
BEFORE UPDATE ON campaigns
FOR EACH ROW EXECUTE FUNCTION campaigns_guard_update();

-- Award ownership, currency, amount and idempotency key are immutable. Only
-- posting state, ledger reference and failure details may change.
CREATE OR REPLACE FUNCTION campaign_awards_guard_update()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
  IF NEW.id IS DISTINCT FROM OLD.id
    OR NEW.campaign_id IS DISTINCT FROM OLD.campaign_id
    OR NEW.creator_user_id IS DISTINCT FROM OLD.creator_user_id
    OR NEW.currency IS DISTINCT FROM OLD.currency
    OR NEW.amount_minor IS DISTINCT FROM OLD.amount_minor
    OR NEW.idempotency_key IS DISTINCT FROM OLD.idempotency_key
    OR NEW.created_at IS DISTINCT FROM OLD.created_at
  THEN
    RAISE EXCEPTION 'campaign award identity is immutable'
      USING ERRCODE = 'restrict_violation';
  END IF;
  RETURN NEW;
END;
$$;

CREATE TRIGGER campaign_awards_immutable_fields
BEFORE UPDATE ON campaign_awards
FOR EACH ROW EXECUTE FUNCTION campaign_awards_guard_update();
