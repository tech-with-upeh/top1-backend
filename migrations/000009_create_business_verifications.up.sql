-- Tier 3 verifies the legal entity through Didit's hosted KYB flow (registry
-- lookup). It is tied to one business profile and is not reused across
-- businesses. Business start fields are separate from representative (tier 2)
-- verification so both can coexist on a profile.

CREATE TABLE IF NOT EXISTS business_verifications (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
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
    consent_given_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    submitted_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    decided_at TIMESTAMPTZ,
    last_event_at TIMESTAMPTZ,
    decision JSONB,
    summary JSONB,
    failure_reason TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS business_verifications_profile_idx
    ON business_verifications (profile_id);
CREATE INDEX IF NOT EXISTS business_verifications_user_idx
    ON business_verifications (user_id);
CREATE INDEX IF NOT EXISTS business_verifications_status_idx
    ON business_verifications (status);

-- Only one unfinished attempt per business at a time.
CREATE UNIQUE INDEX IF NOT EXISTS business_verifications_one_live
    ON business_verifications (profile_id)
    WHERE status IN (
        'created',
        'in_progress',
        'awaiting_user',
        'in_review',
        'resubmitted'
    );

ALTER TABLE business_profiles
    ADD COLUMN IF NOT EXISTS business_verified_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS business_verified_by UUID
        REFERENCES users (id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS business_verified_role TEXT,
    ADD COLUMN IF NOT EXISTS business_legal_name TEXT,
    ADD COLUMN IF NOT EXISTS business_registration_number TEXT,
    ADD COLUMN IF NOT EXISTS business_registry_country TEXT,
    ADD COLUMN IF NOT EXISTS business_registry_status TEXT;
