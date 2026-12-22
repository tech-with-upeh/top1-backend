-- Creator review pipeline: automated social metrics fetch (SocialLens) and
-- scoring, a human review queue, and a 6-hour auto-decision fallback that
-- starts when enrichment finishes.

ALTER TABLE creator_social_accounts
  DROP CONSTRAINT IF EXISTS creator_social_accounts_metrics_source_check;

ALTER TABLE creator_social_accounts
  ADD CONSTRAINT creator_social_accounts_metrics_source_check
  CHECK (metrics_source IN ('platform_api', 'creator_reported', 'top1_assessed', 'sociallens'));

CREATE TABLE IF NOT EXISTS creator_reviews (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  profile_id UUID NOT NULL
    REFERENCES profiles (id) ON DELETE CASCADE,
  user_id UUID NOT NULL
    REFERENCES users (id) ON DELETE CASCADE,

  status TEXT NOT NULL DEFAULT 'fetching'
    CHECK (status IN (
      'fetching',
      'pending_review',
      'needs_manual_review',
      'approved',
      'rejected'
    )),

  -- 0-100 score and creator size tier computed from fetched metrics.
  score INTEGER CHECK (score >= 0 AND score <= 100),
  tier TEXT CHECK (tier IN ('nano', 'micro', 'mid', 'macro', 'mega')),

  -- Per-account fetch snapshots, errors and score breakdown.
  signals JSONB NOT NULL DEFAULT '{}'::jsonb,
  last_error TEXT,

  fetched_at TIMESTAMPTZ,
  -- Deadline for the 6-hour human review window. Set only when enrichment
  -- finishes with complete data and the review enters pending_review.
  auto_decide_at TIMESTAMPTZ,

  decided_at TIMESTAMPTZ,
  decision_source TEXT CHECK (decision_source IN ('human', 'auto')),
  decided_by UUID REFERENCES users (id) ON DELETE SET NULL,
  decision_reason TEXT,

  created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- Only one active review per creator profile.
CREATE UNIQUE INDEX IF NOT EXISTS creator_reviews_one_active
  ON creator_reviews (profile_id)
  WHERE status IN ('fetching', 'pending_review', 'needs_manual_review');

CREATE INDEX IF NOT EXISTS creator_reviews_status_auto_idx
  ON creator_reviews (status, auto_decide_at);

CREATE INDEX IF NOT EXISTS creator_reviews_profile_idx
  ON creator_reviews (profile_id, created_at DESC);
