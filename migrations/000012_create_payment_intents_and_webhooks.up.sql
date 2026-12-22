-- Payments Phase 2: Flutterwave webhook intake and durable payment intents.
--
-- Payment intents are created by Top1 before a Flutterwave checkout is
-- initialized. A webhook may only credit the ledger when the provider's
-- authoritative transaction verification matches a recorded intent's currency
-- and exact amount.

CREATE TABLE IF NOT EXISTS payment_intents (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id UUID NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
  provider TEXT NOT NULL DEFAULT 'flutterwave'
    CHECK (provider IN ('flutterwave')),
  tx_ref TEXT NOT NULL UNIQUE
    CHECK (char_length(tx_ref) BETWEEN 1 AND 128),
  currency CHAR(3) NOT NULL
    CHECK (currency IN ('NGN', 'USD')),
  amount_minor BIGINT NOT NULL CHECK (amount_minor > 0),

  status TEXT NOT NULL DEFAULT 'pending'
    CHECK (status IN (
      'pending',
      'processing',
      'succeeded',
      'failed',
      'cancelled',
      'expired'
    )),

  provider_transaction_id TEXT UNIQUE,
  provider_status TEXT,
  failure_reason TEXT,
  succeeded_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS payment_intents_user_created_idx
  ON payment_intents (user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS payment_intents_status_idx
  ON payment_intents (status);

-- Intent ownership, purpose and amount are immutable; only payment state and
-- provider references change.
CREATE OR REPLACE FUNCTION payment_intents_guard_update()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
  IF NEW.id IS DISTINCT FROM OLD.id
    OR NEW.user_id IS DISTINCT FROM OLD.user_id
    OR NEW.provider IS DISTINCT FROM OLD.provider
    OR NEW.tx_ref IS DISTINCT FROM OLD.tx_ref
    OR NEW.currency IS DISTINCT FROM OLD.currency
    OR NEW.amount_minor IS DISTINCT FROM OLD.amount_minor
    OR NEW.created_at IS DISTINCT FROM OLD.created_at
  THEN
    RAISE EXCEPTION 'payment intent identity is immutable'
      USING ERRCODE = 'restrict_violation';
  END IF;
  RETURN NEW;
END;
$$;

CREATE TRIGGER payment_intents_immutable_fields
BEFORE UPDATE ON payment_intents
FOR EACH ROW EXECUTE FUNCTION payment_intents_guard_update();

-- Every authenticated webhook delivery is archived. payload_hash dedupes the
-- exact same delivery retried by Flutterwave. Processing state, outcome and
-- attempt counters are the only mutable fields.
CREATE TABLE IF NOT EXISTS flutterwave_webhook_events (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  payload_hash TEXT NOT NULL UNIQUE
    CHECK (char_length(payload_hash) = 64),
  event_type TEXT NOT NULL
    CHECK (char_length(event_type) > 0),
  provider_tx_ref TEXT,
  provider_transaction_id TEXT,
  payload JSONB NOT NULL,

  status TEXT NOT NULL DEFAULT 'received'
    CHECK (status IN (
      'received',
      'processing',
      'processed',
      'ignored',
      'failed'
    )),
  outcome TEXT,
  attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
  last_error TEXT,

  received_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  processed_at TIMESTAMPTZ,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS flutterwave_webhook_events_status_idx
  ON flutterwave_webhook_events (status, received_at);

CREATE INDEX IF NOT EXISTS flutterwave_webhook_events_tx_ref_idx
  ON flutterwave_webhook_events (provider_tx_ref)
  WHERE provider_tx_ref IS NOT NULL;

CREATE INDEX IF NOT EXISTS flutterwave_webhook_events_provider_tx_idx
  ON flutterwave_webhook_events (provider_transaction_id)
  WHERE provider_transaction_id IS NOT NULL;

CREATE OR REPLACE FUNCTION flutterwave_webhook_events_guard_update()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
  IF NEW.id IS DISTINCT FROM OLD.id
    OR NEW.payload_hash IS DISTINCT FROM OLD.payload_hash
    OR NEW.event_type IS DISTINCT FROM OLD.event_type
    OR NEW.provider_tx_ref IS DISTINCT FROM OLD.provider_tx_ref
    OR NEW.provider_transaction_id IS DISTINCT FROM OLD.provider_transaction_id
    OR NEW.payload IS DISTINCT FROM OLD.payload
    OR NEW.received_at IS DISTINCT FROM OLD.received_at
  THEN
    RAISE EXCEPTION 'flutterwave webhook delivery fields are immutable'
      USING ERRCODE = 'restrict_violation';
  END IF;
  RETURN NEW;
END;
$$;

CREATE TRIGGER flutterwave_webhook_events_immutable_fields
BEFORE UPDATE ON flutterwave_webhook_events
FOR EACH ROW EXECUTE FUNCTION flutterwave_webhook_events_guard_update();
