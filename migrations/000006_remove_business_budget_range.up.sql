-- Campaign budget is collected when a campaign is created, not while a
-- business is onboarding.
ALTER TABLE business_profiles
  DROP COLUMN IF EXISTS budget_range;
