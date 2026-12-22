-- Normalize existing emails before adding the case-insensitive unique index.
UPDATE users
SET email = lower(trim(email))
WHERE email <> lower(trim(email));

-- Duplicate case variants will make this fail on purpose. Resolve them first.
CREATE UNIQUE INDEX IF NOT EXISTS users_email_lower_key ON users (lower(email));

-- Use timezone-aware timestamps consistently.
ALTER TABLE users
  ALTER COLUMN created_at TYPE TIMESTAMPTZ USING created_at AT TIME ZONE 'UTC',
  ALTER COLUMN updated_at TYPE TIMESTAMPTZ USING updated_at AT TIME ZONE 'UTC';

-- OTP hardening.
ALTER TABLE email_verifications
  ADD COLUMN IF NOT EXISTS attempts INTEGER NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS locked_until TIMESTAMPTZ NULL;

-- Refresh-token sessions are grouped into families so a replayed token can
-- revoke the whole session family.
ALTER TABLE refresh_tokens
  ADD COLUMN IF NOT EXISTS family_id UUID;

UPDATE refresh_tokens
SET family_id = gen_random_uuid()
WHERE family_id IS NULL;

ALTER TABLE refresh_tokens
  ALTER COLUMN family_id SET NOT NULL;

CREATE INDEX IF NOT EXISTS idx_refresh_tokens_family_id
  ON refresh_tokens (family_id);
