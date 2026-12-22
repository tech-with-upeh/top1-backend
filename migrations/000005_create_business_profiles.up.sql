-- A user may own multiple businesses. There is intentionally no unique index on
-- (user_id, profile_type) for business profiles.
--
-- verification_tier:
--   1 = onboarded (assigned here)
--   2 = owner identity verified
--   3 = CAC / corporate legal verified
CREATE TABLE IF NOT EXISTS business_profiles (
  profile_id UUID PRIMARY KEY
    REFERENCES profiles (id) ON DELETE CASCADE,

  verification_tier SMALLINT NOT NULL DEFAULT 1
    CHECK (verification_tier BETWEEN 1 AND 3),
  tier_updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,

  industry TEXT NOT NULL
    CHECK (industry IN (
      'restaurant_hospitality',
      'fashion_beauty',
      'ecommerce_consumer',
      'technology_apps',
      'events_entertainment',
      'local_services',
      'health_wellness',
      'finance',
      'education',
      'other'
    )),
  business_type TEXT NOT NULL DEFAULT 'brand'
    CHECK (business_type IN ('brand', 'agency', 'other')),
  website TEXT,
  company_size TEXT NOT NULL
    CHECK (company_size IN ('1-10', '11-50', '51-200', '201-1000', '1000+')),
  contact_role TEXT,
  goals TEXT[] NOT NULL DEFAULT '{}',

  target_primary_country CHAR(2)
    CHECK (target_primary_country = upper(target_primary_country)),
  target_other_countries TEXT[] NOT NULL DEFAULT '{}',
  target_age_ranges TEXT[] NOT NULL DEFAULT '{}',
  target_languages TEXT[] NOT NULL DEFAULT '{}',

  preferred_platforms TEXT[] NOT NULL DEFAULT '{}',
  preferred_niches TEXT[] NOT NULL DEFAULT '{}',
  preferred_content_formats TEXT[] NOT NULL DEFAULT '{}',
  budget_range TEXT
    CHECK (budget_range IN (
      'under_500k',
      '500k_1m',
      '1m_5m',
      '5m_plus',
      'not_sure'
    )),

  created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS business_profiles_tier_idx
  ON business_profiles (verification_tier);

CREATE INDEX IF NOT EXISTS business_profiles_industry_idx
  ON business_profiles (industry);

CREATE INDEX IF NOT EXISTS business_profiles_goals_gin
  ON business_profiles USING GIN (goals);

CREATE INDEX IF NOT EXISTS business_profiles_target_countries_gin
  ON business_profiles USING GIN (target_other_countries);

CREATE INDEX IF NOT EXISTS business_profiles_target_age_ranges_gin
  ON business_profiles USING GIN (target_age_ranges);

CREATE INDEX IF NOT EXISTS business_profiles_target_languages_gin
  ON business_profiles USING GIN (target_languages);

CREATE INDEX IF NOT EXISTS business_profiles_platforms_gin
  ON business_profiles USING GIN (preferred_platforms);

CREATE INDEX IF NOT EXISTS business_profiles_niches_gin
  ON business_profiles USING GIN (preferred_niches);

CREATE INDEX IF NOT EXISTS business_profiles_formats_gin
  ON business_profiles USING GIN (preferred_content_formats);
