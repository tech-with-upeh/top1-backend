ALTER TABLE payouts
  DROP CONSTRAINT IF EXISTS payouts_conversion_fee_currency_check,
  DROP CONSTRAINT IF EXISTS payouts_conversion_fee_minor_check,
  DROP CONSTRAINT IF EXISTS payouts_conversion_amount_minor_check,
  DROP CONSTRAINT IF EXISTS payouts_fee_currency_check;
ALTER TABLE payouts
  DROP COLUMN IF EXISTS conversion_fee_currency,
  DROP COLUMN IF EXISTS conversion_fee_minor,
  DROP COLUMN IF EXISTS conversion_amount_minor,
  DROP COLUMN IF EXISTS fee_currency;

ALTER TABLE wallet_conversions
  DROP CONSTRAINT IF EXISTS wallet_conversions_fee_currency_check,
  DROP CONSTRAINT IF EXISTS wallet_conversions_fee_minor_check;
ALTER TABLE wallet_conversions
  DROP COLUMN IF EXISTS fee_currency,
  DROP COLUMN IF EXISTS fee_minor;
