ALTER TABLE wallets DROP CONSTRAINT IF EXISTS wallets_user_id_key;

ALTER TABLE ledger_accounts DROP CONSTRAINT IF EXISTS ledger_accounts_currency_check;
ALTER TABLE ledger_transactions DROP CONSTRAINT IF EXISTS ledger_transactions_currency_check;
ALTER TABLE wallets DROP CONSTRAINT IF EXISTS wallets_currency_check;
ALTER TABLE payment_intents DROP CONSTRAINT IF EXISTS payment_intents_currency_check;
ALTER TABLE campaigns DROP CONSTRAINT IF EXISTS campaigns_currency_check;
ALTER TABLE campaign_awards DROP CONSTRAINT IF EXISTS campaign_awards_currency_check;
ALTER TABLE payouts DROP CONSTRAINT IF EXISTS payouts_currency_check;

ALTER TABLE ledger_accounts ALTER COLUMN currency TYPE CHAR(3);
ALTER TABLE ledger_transactions ALTER COLUMN currency TYPE CHAR(3);
ALTER TABLE ledger_entries ALTER COLUMN currency TYPE CHAR(3);
ALTER TABLE wallets ALTER COLUMN currency TYPE CHAR(3);
ALTER TABLE payment_intents ALTER COLUMN currency TYPE CHAR(3);
ALTER TABLE campaigns ALTER COLUMN currency TYPE CHAR(3);
ALTER TABLE campaign_awards ALTER COLUMN currency TYPE CHAR(3);
ALTER TABLE payouts ALTER COLUMN currency TYPE CHAR(3);

ALTER TABLE ledger_accounts
  ADD CONSTRAINT ledger_accounts_currency_check
    CHECK (char_length(currency) = 3 AND currency = upper(currency));
ALTER TABLE ledger_transactions
  ADD CONSTRAINT ledger_transactions_currency_check
    CHECK (char_length(currency) = 3 AND currency = upper(currency));
ALTER TABLE wallets
  ADD CONSTRAINT wallets_currency_check
    CHECK (char_length(currency) = 3 AND currency = upper(currency));
ALTER TABLE payment_intents
  ADD CONSTRAINT payment_intents_currency_check
    CHECK (currency IN ('NGN', 'USD'));
ALTER TABLE campaigns
  ADD CONSTRAINT campaigns_currency_check
    CHECK (currency IN ('NGN', 'USD'));
ALTER TABLE campaign_awards
  ADD CONSTRAINT campaign_awards_currency_check
    CHECK (currency IN ('NGN', 'USD'));
ALTER TABLE payouts
  ADD CONSTRAINT payouts_currency_check
    CHECK (currency IN ('NGN', 'USD'));

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_nationality_check;
ALTER TABLE users DROP COLUMN IF EXISTS nationality;
