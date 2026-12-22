-- Payments Phase 8: nationality-driven single-wallet model and wider asset
-- currency codes (fiat + USDT/USDC). Existing dev ledger/payment data is reset
-- because the previous model created both NGN and USD wallets per user.

ALTER TABLE users
  ADD COLUMN IF NOT EXISTS nationality VARCHAR(2) NOT NULL DEFAULT 'NG';

ALTER TABLE users
  DROP CONSTRAINT IF EXISTS users_nationality_check;
ALTER TABLE users
  ADD CONSTRAINT users_nationality_check
    CHECK (nationality = upper(nationality) AND nationality ~ '^[A-Z]{2}$');

-- Dev reset: remove legacy multi-currency wallets and payment history so the
-- single-wallet invariant can be enforced cleanly. User accounts are preserved.
TRUNCATE TABLE
  flutterwave_virtual_account_deposits,
  flutterwave_virtual_accounts,
  flutterwave_webhook_events,
  payment_intents,
  campaign_awards,
  campaigns,
  payouts,
  ledger_entries,
  wallets,
  ledger_transactions,
  ledger_accounts
CASCADE;

ALTER TABLE ledger_accounts DROP CONSTRAINT IF EXISTS ledger_accounts_currency_check;
ALTER TABLE ledger_transactions DROP CONSTRAINT IF EXISTS ledger_transactions_currency_check;
ALTER TABLE wallets DROP CONSTRAINT IF EXISTS wallets_currency_check;
ALTER TABLE payment_intents DROP CONSTRAINT IF EXISTS payment_intents_currency_check;
ALTER TABLE campaigns DROP CONSTRAINT IF EXISTS campaigns_currency_check;
ALTER TABLE campaign_awards DROP CONSTRAINT IF EXISTS campaign_awards_currency_check;
ALTER TABLE payouts DROP CONSTRAINT IF EXISTS payouts_currency_check;

ALTER TABLE ledger_accounts ALTER COLUMN currency TYPE VARCHAR(16);
ALTER TABLE ledger_transactions ALTER COLUMN currency TYPE VARCHAR(16);
ALTER TABLE ledger_entries ALTER COLUMN currency TYPE VARCHAR(16);
ALTER TABLE wallets ALTER COLUMN currency TYPE VARCHAR(16);
ALTER TABLE payment_intents ALTER COLUMN currency TYPE VARCHAR(16);
ALTER TABLE campaigns ALTER COLUMN currency TYPE VARCHAR(16);
ALTER TABLE campaign_awards ALTER COLUMN currency TYPE VARCHAR(16);
ALTER TABLE payouts ALTER COLUMN currency TYPE VARCHAR(16);

ALTER TABLE ledger_accounts
  ADD CONSTRAINT ledger_accounts_currency_check
    CHECK (currency = upper(currency) AND char_length(currency) BETWEEN 3 AND 16);
ALTER TABLE ledger_transactions
  ADD CONSTRAINT ledger_transactions_currency_check
    CHECK (currency = upper(currency) AND char_length(currency) BETWEEN 3 AND 16);
ALTER TABLE wallets
  ADD CONSTRAINT wallets_currency_check
    CHECK (currency = upper(currency) AND char_length(currency) BETWEEN 3 AND 16);
ALTER TABLE payment_intents
  ADD CONSTRAINT payment_intents_currency_check
    CHECK (currency = upper(currency) AND char_length(currency) BETWEEN 3 AND 16);
ALTER TABLE campaigns
  ADD CONSTRAINT campaigns_currency_check
    CHECK (currency = upper(currency) AND char_length(currency) BETWEEN 3 AND 16);
ALTER TABLE campaign_awards
  ADD CONSTRAINT campaign_awards_currency_check
    CHECK (currency = upper(currency) AND char_length(currency) BETWEEN 3 AND 16);
ALTER TABLE payouts
  ADD CONSTRAINT payouts_currency_check
    CHECK (currency = upper(currency) AND char_length(currency) BETWEEN 3 AND 16);

-- One wallet per user in the new model.
ALTER TABLE wallets
  DROP CONSTRAINT IF EXISTS wallets_user_id_key;
ALTER TABLE wallets
  ADD CONSTRAINT wallets_user_id_key UNIQUE (user_id);
