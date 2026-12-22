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

ALTER TABLE payouts DROP COLUMN IF EXISTS payout_details_encrypted;

DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM payouts WHERE account_bank = '') THEN
    ALTER TABLE payouts DROP CONSTRAINT IF EXISTS payouts_account_bank_check;
    ALTER TABLE payouts
      ADD CONSTRAINT payouts_account_bank_check
        CHECK (char_length(account_bank) BETWEEN 1 AND 64);
  END IF;
END;
$$;
