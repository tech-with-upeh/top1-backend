-- Tier 2 verifies an authorized representative of the business, not strictly
-- its owner. Rename the tier-2 domain accordingly and add the membership
-- foundation that will let owners/admins add the people who may represent it.

ALTER TABLE owner_verification_sessions RENAME TO representative_verifications;

-- Constraint names survive a table rename, so rename them explicitly.
DO $$
DECLARE
    item RECORD;
BEGIN
    FOR item IN
        SELECT conname
        FROM pg_constraint
        WHERE conrelid = 'representative_verifications'::regclass
          AND conname LIKE 'owner_verification_sessions%'
    LOOP
        EXECUTE format(
            'ALTER TABLE representative_verifications RENAME CONSTRAINT %I TO %I',
            item.conname,
            replace(item.conname, 'owner_verification_sessions', 'representative_verifications')
        );
    END LOOP;
END $$;

ALTER INDEX IF EXISTS owner_verification_sessions_profile_idx
    RENAME TO representative_verifications_profile_idx;
ALTER INDEX IF EXISTS owner_verification_sessions_user_idx
    RENAME TO representative_verifications_user_idx;
ALTER INDEX IF EXISTS owner_verification_sessions_status_idx
    RENAME TO representative_verifications_status_idx;
ALTER INDEX IF EXISTS owner_verification_sessions_one_live
    RENAME TO representative_verifications_one_live;

ALTER TABLE business_profiles
    RENAME COLUMN owner_verified_at TO representative_verified_at;
ALTER TABLE business_profiles
    RENAME COLUMN owner_kyc_expires_at TO representative_kyc_expires_at;

ALTER TABLE business_profiles
    ADD COLUMN IF NOT EXISTS representative_verified_by UUID
        REFERENCES users (id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS representative_role TEXT;

-- Who may act for the business. Invitations may target an email that has no
-- Top1 account yet; user_id is filled in when the person accepts.
CREATE TABLE IF NOT EXISTS business_members (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    profile_id UUID NOT NULL
        REFERENCES business_profiles (profile_id) ON DELETE CASCADE,
    user_id UUID REFERENCES users (id) ON DELETE SET NULL,
    email VARCHAR(254) NOT NULL,
    role TEXT NOT NULL DEFAULT 'employee'
        CHECK (role IN (
            'owner',
            'admin',
            'cfo',
            'cto',
            'legal',
            'finance',
            'marketing',
            'employee'
        )),
    status TEXT NOT NULL DEFAULT 'invited'
        CHECK (status IN ('invited', 'active', 'removed')),
    invited_by UUID REFERENCES users (id) ON DELETE SET NULL,
    invited_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    joined_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE UNIQUE INDEX IF NOT EXISTS business_members_profile_email_key
    ON business_members (profile_id, lower(email))
    WHERE status <> 'removed';

CREATE UNIQUE INDEX IF NOT EXISTS business_members_profile_user_key
    ON business_members (profile_id, user_id)
    WHERE user_id IS NOT NULL
      AND status <> 'removed';

CREATE INDEX IF NOT EXISTS business_members_user_idx
    ON business_members (user_id)
    WHERE status = 'active';

CREATE INDEX IF NOT EXISTS business_members_profile_idx
    ON business_members (profile_id, created_at);

-- Every existing business gets its creator as the active owner member, so the
-- membership table is authoritative from day one.
INSERT INTO business_members (
    profile_id,
    user_id,
    email,
    role,
    status,
    joined_at
)
SELECT
    b.profile_id,
    p.user_id,
    u.email,
    'owner',
    'active',
    p.created_at
FROM business_profiles b
JOIN profiles p ON p.id = b.profile_id
JOIN users u ON u.id = p.user_id
ON CONFLICT DO NOTHING;

-- Backfill provenance for businesses verified before this migration.
UPDATE business_profiles b
SET representative_verified_by = latest.user_id,
    representative_role = COALESCE(
        (
            SELECT member.role
            FROM business_members member
            WHERE member.profile_id = b.profile_id
              AND member.user_id = latest.user_id
              AND member.status = 'active'
            LIMIT 1
        ),
        'owner'
    )
FROM (
    SELECT DISTINCT ON (profile_id) profile_id, user_id
    FROM representative_verifications
    WHERE status = 'approved'
    ORDER BY profile_id, decided_at DESC NULLS LAST, created_at DESC
) AS latest
WHERE latest.profile_id = b.profile_id
  AND b.representative_verified_by IS NULL;
