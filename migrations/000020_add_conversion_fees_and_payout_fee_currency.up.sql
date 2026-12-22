-- Payments Phase 8: explicit fee fields and conversion amount for multi-leg
-- fiat <-> USDT/USDC conversions and payouts.

ALTER TABLE wallet_conversions
  ADD COLUMN IF NOT EXISTS fee_minor BIGINT NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS fee_currency VARCHAR(16);

ALTER TABLE wallet_conversions
  DROP CONSTRAINT IF EXISTS wallet_conversions_fee_minor_check;
ALTER TABLE wallet_conversions
  ADD CONSTRAINT wallet_conversions_fee_minor_check CHECK (fee_minor >= 0);
ALTER TABLE wallet_conversions
  DROP CONSTRAINT IF EXISTS wallet_conversions_fee_currency_check;
ALTER TABLE wallet_conversions
  ADD CONSTRAINT wallet_conversions_fee_currency_check
    CHECK (fee_currency IS NULL OR (fee_currency = upper(fee_currency) AND char_length(fee_currency) BETWEEN 3 AND 16));

ALTER TABLE payouts
  ADD COLUMN IF NOT EXISTS fee_currency VARCHAR(16),
  ADD COLUMN IF NOT EXISTS conversion_amount_minor BIGINT NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS conversion_fee_minor BIGINT NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS conversion_fee_currency VARCHAR(16);

ALTER TABLE payouts
  DROP CONSTRAINT IF EXISTS payouts_fee_currency_check;
ALTER TABLE payouts
  ADD CONSTRAINT payouts_fee_currency_check
    CHECK (fee_currency IS NULL OR (fee_currency = upper(fee_currency) AND char_length(fee_currency) BETWEEN 3 AND 16));
ALTER TABLE payouts
  DROP CONSTRAINT IF EXISTS payouts_conversion_amount_minor_check;
ALTER TABLE payouts
  ADD CONSTRAINT payouts_conversion_amount_minor_check CHECK (conversion_amount_minor >= 0);
ALTER TABLE payouts
  DROP CONSTRAINT IF EXISTS payouts_conversion_fee_minor_check;
ALTER TABLE payouts
  ADD CONSTRAINT payouts_conversion_fee_minor_check CHECK (conversion_fee_minor >= 0);
ALTER TABLE payouts
  DROP CONSTRAINT IF EXISTS payouts_conversion_fee_currency_check;
ALTER TABLE payouts
  ADD CONSTRAINT payouts_conversion_fee_currency_check
    CHECK (conversion_fee_currency IS NULL OR (conversion_fee_currency = upper(conversion_fee_currency) AND char_length(conversion_fee_currency) BETWEEN 3 AND 16));

UPDATE payouts SET fee_currency = currency WHERE fee_currency IS NULL;
