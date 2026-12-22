-- Clear provider metrics before restoring the narrower metrics_source check.
UPDATE creator_social_accounts
SET metrics_source = NULL,
    metrics_updated_at = NULL,
    verified_at = NULL,
    verification_method = NULL
WHERE metrics_source = 'sociallens';

ALTER TABLE creator_social_accounts
  DROP CONSTRAINT IF EXISTS creator_social_accounts_metrics_source_check;

ALTER TABLE creator_social_accounts
  ADD CONSTRAINT creator_social_accounts_metrics_source_check
  CHECK (metrics_source IN ('platform_api', 'creator_reported', 'top1_assessed'));

DROP TABLE IF EXISTS creator_reviews;
