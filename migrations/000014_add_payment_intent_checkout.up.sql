-- Payments Phase 4: checkout initialization state for wallet top-up payment
-- intents and per-user create idempotency.

ALTER TABLE payment_intents
  ADD COLUMN IF NOT EXISTS client_idempotency_key TEXT
    CHECK (
      client_idempotency_key IS NULL
      OR char_length(client_idempotency_key) BETWEEN 1 AND 128
    ),
  ADD COLUMN IF NOT EXISTS checkout_url TEXT
    CHECK (
      checkout_url IS NULL
      OR char_length(checkout_url) BETWEEN 1 AND 2048
    ),
  ADD COLUMN IF NOT EXISTS checkout_initializing_at TIMESTAMPTZ,
  ADD COLUMN IF NOT EXISTS checkout_initialized_at TIMESTAMPTZ,
  ADD COLUMN IF NOT EXISTS checkout_last_error TEXT;

CREATE UNIQUE INDEX IF NOT EXISTS payment_intents_user_idempotency_key_idx
  ON payment_intents (user_id, client_idempotency_key)
  WHERE client_idempotency_key IS NOT NULL;

-- Keep intent identity immutable, make the create idempotency key immutable,
-- and freeze checkout_url/checkout_initialized_at once a checkout link has
-- been recorded.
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
    OR NEW.client_idempotency_key IS DISTINCT FROM OLD.client_idempotency_key
    OR NEW.created_at IS DISTINCT FROM OLD.created_at
  THEN
    RAISE EXCEPTION 'payment intent identity is immutable'
      USING ERRCODE = 'restrict_violation';
  END IF;

  IF OLD.checkout_url IS NOT NULL AND (
    NEW.checkout_url IS DISTINCT FROM OLD.checkout_url
    OR NEW.checkout_initialized_at IS DISTINCT FROM OLD.checkout_initialized_at
  ) THEN
    RAISE EXCEPTION 'payment intent checkout link is immutable'
      USING ERRCODE = 'restrict_violation';
  END IF;

  RETURN NEW;
END;
$$;
