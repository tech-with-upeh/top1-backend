DROP TABLE IF EXISTS didit_webhook_events;

DROP TABLE IF EXISTS owner_verification_sessions;

ALTER TABLE business_profiles
  DROP COLUMN IF EXISTS owner_kyc_expires_at,
  DROP COLUMN IF EXISTS owner_verified_at;
