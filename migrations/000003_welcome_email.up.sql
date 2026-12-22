-- Tracks the one-time welcome/onboarding email so login and verification can
-- both attempt it without sending duplicates.
ALTER TABLE users
  ADD COLUMN IF NOT EXISTS welcome_email_sent_at TIMESTAMPTZ NULL;
