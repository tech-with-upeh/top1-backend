-- name: CreateBusinessVerification :one
INSERT INTO business_verifications (
    profile_id,
    user_id,
    provider_session_id,
    session_url,
    status,
    consent_given_at,
    submitted_at
)
VALUES ($1, $2, $3, $4, 'created', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
RETURNING *;

-- name: GetBusinessVerificationByProviderID :one
SELECT *
FROM business_verifications
WHERE provider_session_id = $1;

-- name: GetLatestBusinessVerificationByProfileID :one
SELECT *
FROM business_verifications
WHERE profile_id = $1
ORDER BY created_at DESC
LIMIT 1;

-- name: GetLiveBusinessVerificationByProfileID :one
SELECT *
FROM business_verifications
WHERE profile_id = $1
  AND status IN (
    'created',
    'in_progress',
    'awaiting_user',
    'in_review',
    'resubmitted'
  )
ORDER BY created_at DESC
LIMIT 1;

-- name: UpdateBusinessVerification :exec
UPDATE business_verifications
SET status = $2,
    summary = $3,
    decision = $4,
    failure_reason = $5,
    decided_at = $6,
    last_event_at = CURRENT_TIMESTAMP,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1;

-- name: SetBusinessVerified :exec
UPDATE business_profiles
SET verification_tier = GREATEST(verification_tier, 3),
    tier_updated_at = CASE
        WHEN verification_tier < 3 THEN CURRENT_TIMESTAMP
        ELSE tier_updated_at
    END,
    business_verified_at = COALESCE(business_verified_at, CURRENT_TIMESTAMP),
    business_verified_by = $2,
    business_verified_role = $3,
    business_legal_name = $4,
    business_registration_number = $5,
    business_registry_country = $6,
    business_registry_status = $7
WHERE profile_id = $1;
