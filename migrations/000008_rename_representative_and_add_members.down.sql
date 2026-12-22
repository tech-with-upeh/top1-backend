ALTER TABLE business_profiles
    DROP COLUMN IF EXISTS representative_verified_by,
    DROP COLUMN IF EXISTS representative_role;

DROP TABLE IF EXISTS business_members;

ALTER TABLE business_profiles
    RENAME COLUMN representative_verified_at TO owner_verified_at;
ALTER TABLE business_profiles
    RENAME COLUMN representative_kyc_expires_at TO owner_kyc_expires_at;

ALTER INDEX IF EXISTS representative_verifications_profile_idx
    RENAME TO owner_verification_sessions_profile_idx;
ALTER INDEX IF EXISTS representative_verifications_user_idx
    RENAME TO owner_verification_sessions_user_idx;
ALTER INDEX IF EXISTS representative_verifications_status_idx
    RENAME TO owner_verification_sessions_status_idx;
ALTER INDEX IF EXISTS representative_verifications_one_live
    RENAME TO owner_verification_sessions_one_live;

ALTER TABLE representative_verifications RENAME TO owner_verification_sessions;

DO $$
DECLARE
    item RECORD;
BEGIN
    FOR item IN
        SELECT conname
        FROM pg_constraint
        WHERE conrelid = 'owner_verification_sessions'::regclass
          AND conname LIKE 'representative_verifications%'
    LOOP
        EXECUTE format(
            'ALTER TABLE owner_verification_sessions RENAME CONSTRAINT %I TO %I',
            item.conname,
            replace(item.conname, 'representative_verifications', 'owner_verification_sessions')
        );
    END LOOP;
END $$;
