DROP INDEX IF EXISTS idx_refresh_tokens_family_id;
ALTER TABLE refresh_tokens DROP COLUMN IF EXISTS family_id;

ALTER TABLE email_verifications
  DROP COLUMN IF EXISTS locked_until,
  DROP COLUMN IF EXISTS attempts;

ALTER TABLE users
  ALTER COLUMN created_at TYPE TIMESTAMP USING created_at AT TIME ZONE 'UTC',
  ALTER COLUMN updated_at TYPE TIMESTAMP USING updated_at AT TIME ZONE 'UTC';

DROP INDEX IF EXISTS users_email_lower_key;
