-- Tier 2 (owner) verification runs through Didit's hosted KYC flow. Didit owns
-- the identity data; we keep the session linkage, the decision summary and the
-- resulting tier state.
--
-- One row per attempt. A partial unique index keeps a single live attempt per
-- business so a retry cannot create two sessions at once.

ALTER TABLE business_profiles
  ADD COLUMN IF NOT EXISTS owner_verified_at TIMESTAMPTZ,
  ADD COLUMN IF NOT EXISTS owner_kyc_expires_at TIMESTAMPTZ;

CREATE TABLE IF NOT EXISTS owner_verification_sessions (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid (),
  profile_id UUID NOT NULL
    REFERENCES business_profiles (profile_id) ON DELETE CASCADE,
  user_id UUID NOT NULL
    REFERENCES users (id) ON DELETE CASCADE,

  provider TEXT NOT NULL DEFAULT 'didit'
    CHECK (provider IN ('didit')),
  provider_session_id TEXT UNIQUE,
  session_url TEXT,

  status TEXT NOT NULL DEFAULT 'created'
    CHECK (status IN (
      'created',
      'in_progress',
      'awaiting_user',
      'in_review',
      'approved',
      'declined',
      'resubmitted',
      'abandoned',
      'expired',
      'kyc_expired'
    )),

  consent_given_at TIMESTAMPTZ,
  submitted_at TIMESTAMPTZ,
  decided_at TIMESTAMPTZ,
  last_event_at TIMESTAMPTZ,

  -- Full provider decision, kept for audit only. Never returned by the API.
  decision JSONB,
  -- Trimmed, non-sensitive projection used by the API responses.
  summary JSONB,
  failure_reason TEXT,

  created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS owner_verification_sessions_profile_idx
  ON owner_verification_sessions (profile_id, created_at DESC);

CREATE INDEX IF NOT EXISTS owner_verification_sessions_user_idx
  ON owner_verification_sessions (user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS owner_verification_sessions_status_idx
  ON owner_verification_sessions (status);

CREATE UNIQUE INDEX IF NOT EXISTS owner_verification_sessions_one_live
  ON owner_verification_sessions (profile_id)
  WHERE status IN (
    'created',
    'in_progress',
    'awaiting_user',
    'in_review',
    'resubmitted'
  );

-- Idempotency store for Didit webhook deliveries. event_id is stable across
-- retries, so the insert doubles as the dedupe check.
CREATE TABLE IF NOT EXISTS didit_webhook_events (
  event_id TEXT PRIMARY KEY,
  webhook_type TEXT NOT NULL,
  session_id TEXT,
  status TEXT,
  outcome TEXT NOT NULL DEFAULT 'received',
  payload JSONB,
  received_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  processed_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS didit_webhook_events_received_idx
  ON didit_webhook_events (received_at DESC);
