DROP INDEX IF EXISTS payment_intents_user_idempotency_key_idx;

ALTER TABLE payment_intents
  DROP COLUMN IF EXISTS checkout_last_error,
  DROP COLUMN IF EXISTS checkout_initialized_at,
  DROP COLUMN IF EXISTS checkout_initializing_at,
  DROP COLUMN IF EXISTS checkout_url,
  DROP COLUMN IF EXISTS client_idempotency_key;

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
