CREATE TABLE IF NOT EXISTS profiles (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  profile_type TEXT NOT NULL
    CHECK (profile_type IN ('creator', 'business')),
  display_name TEXT NOT NULL
    CHECK (char_length(display_name) BETWEEN 1 AND 60),
  bio TEXT,
  country CHAR(2) NOT NULL
    CHECK (country = upper(country)),
  city TEXT,
  timezone TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'draft'
    CHECK (status IN ('draft', 'pending_review', 'active', 'suspended', 'archived')),
  onboarding_completed_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS profiles_user_type_idx
  ON profiles (user_id, profile_type);

CREATE UNIQUE INDEX IF NOT EXISTS profiles_one_creator_per_user
  ON profiles (user_id)
  WHERE profile_type = 'creator';

CREATE TABLE IF NOT EXISTS creator_profiles (
  profile_id UUID PRIMARY KEY
    REFERENCES profiles (id) ON DELETE CASCADE,

  content_languages TEXT[] NOT NULL DEFAULT '{}',
  niches TEXT[] NOT NULL DEFAULT '{}',
  content_formats TEXT[] NOT NULL DEFAULT '{}',

  audience_primary_country CHAR(2),
  audience_other_countries TEXT[] NOT NULL DEFAULT '{}',
  audience_age_ranges TEXT[] NOT NULL DEFAULT '{}',

  availability_status TEXT NOT NULL DEFAULT 'open'
    CHECK (availability_status IN ('open', 'limited', 'closed')),
  max_active_campaigns INTEGER NOT NULL DEFAULT 1
    CHECK (max_active_campaigns >= 0),
  turnaround_days INTEGER NOT NULL DEFAULT 7
    CHECK (turnaround_days > 0),
  next_available DATE,
  willing_to_travel BOOLEAN NOT NULL DEFAULT FALSE,

  available_for_sponsored_posts BOOLEAN NOT NULL DEFAULT TRUE,
  available_for_brand_ambassadorships BOOLEAN NOT NULL DEFAULT FALSE,
  available_for_product_reviews BOOLEAN NOT NULL DEFAULT FALSE,
  available_for_affiliate_campaigns BOOLEAN NOT NULL DEFAULT FALSE,
  available_for_event_appearances BOOLEAN NOT NULL DEFAULT FALSE,

  created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS creator_profiles_niches_gin
  ON creator_profiles USING GIN (niches);

CREATE INDEX IF NOT EXISTS creator_profiles_formats_gin
  ON creator_profiles USING GIN (content_formats);

CREATE INDEX IF NOT EXISTS creator_profiles_languages_gin
  ON creator_profiles USING GIN (content_languages);

CREATE INDEX IF NOT EXISTS creator_profiles_audience_countries_gin
  ON creator_profiles USING GIN (audience_other_countries);

CREATE INDEX IF NOT EXISTS creator_profiles_age_ranges_gin
  ON creator_profiles USING GIN (audience_age_ranges);

CREATE TABLE IF NOT EXISTS creator_social_accounts (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  profile_id UUID NOT NULL
    REFERENCES profiles (id) ON DELETE CASCADE,

  platform TEXT NOT NULL,
  handle TEXT NOT NULL,
  profile_url TEXT NOT NULL,
  best_posts TEXT[] NOT NULL DEFAULT '{}',
  niches TEXT[] NOT NULL DEFAULT '{}',
  content_formats TEXT[] NOT NULL DEFAULT '{}',

  followers BIGINT CHECK (followers >= 0),
  average_views BIGINT CHECK (average_views >= 0),
  engagement_rate NUMERIC(5, 2)
    CHECK (engagement_rate >= 0 AND engagement_rate <= 100),
  metrics_source TEXT
    CHECK (metrics_source IN ('platform_api', 'creator_reported', 'top1_assessed')),
  metrics_updated_at TIMESTAMPTZ,

  verified_at TIMESTAMPTZ,
  verification_method TEXT,

  created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,

  CONSTRAINT creator_social_best_posts_min
    CHECK (cardinality(best_posts) >= 3)
);

CREATE UNIQUE INDEX IF NOT EXISTS creator_social_unique_handle
  ON creator_social_accounts (profile_id, platform, lower(handle));

CREATE INDEX IF NOT EXISTS creator_social_profile_idx
  ON creator_social_accounts (profile_id);
