ALTER TABLE business_profiles
    DROP COLUMN IF EXISTS business_registry_status,
    DROP COLUMN IF EXISTS business_registry_country,
    DROP COLUMN IF EXISTS business_registration_number,
    DROP COLUMN IF EXISTS business_legal_name,
    DROP COLUMN IF EXISTS business_verified_role,
    DROP COLUMN IF EXISTS business_verified_by,
    DROP COLUMN IF EXISTS business_verified_at;

DROP TABLE IF EXISTS business_verifications;
