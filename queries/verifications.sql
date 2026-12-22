-- name: CreateRepresentativeVerification :one
INSERT INTO representative_verifications (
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

-- name: GetRepresentativeVerificationByID :one
SELECT *
FROM representative_verifications
WHERE id = $1;

-- name: GetRepresentativeVerificationByProviderID :one
SELECT *
FROM representative_verifications
WHERE provider_session_id = $1;

-- name: GetLatestRepresentativeVerificationByProfileID :one
SELECT *
FROM representative_verifications
WHERE profile_id = $1
ORDER BY created_at DESC
LIMIT 1;

-- name: GetLiveRepresentativeVerificationByProfileID :one
SELECT *
FROM representative_verifications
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

-- name: GetApprovedRepresentativeVerificationByUserID :one
SELECT *
FROM representative_verifications
WHERE user_id = $1
  AND status = 'approved'
ORDER BY decided_at DESC NULLS LAST, created_at DESC
LIMIT 1;

-- name: UpdateRepresentativeVerification :exec
UPDATE representative_verifications
SET status = $2,
    summary = $3,
    decision = $4,
    failure_reason = $5,
    decided_at = $6,
    last_event_at = CURRENT_TIMESTAMP,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1;

-- name: CreateReusedRepresentativeVerification :one
INSERT INTO representative_verifications (
    profile_id,
    user_id,
    provider,
    status,
    summary,
    consent_given_at,
    submitted_at,
    decided_at
)
VALUES ($1, $2, 'didit', 'approved', $3, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
RETURNING *;

-- name: SetBusinessRepresentativeVerified :exec
UPDATE business_profiles
SET verification_tier = GREATEST(verification_tier, 2),
    tier_updated_at = CASE
        WHEN verification_tier < 2 THEN CURRENT_TIMESTAMP
        ELSE tier_updated_at
    END,
    representative_verified_at = COALESCE(representative_verified_at, CURRENT_TIMESTAMP),
    representative_kyc_expires_at = $4,
    representative_verified_by = $2,
    representative_role = $3
WHERE profile_id = $1;

-- name: CreateDiditWebhookEvent :execrows
INSERT INTO didit_webhook_events (
    event_id,
    webhook_type,
    session_id,
    status,
    payload
)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (event_id) DO NOTHING;

-- name: FinishDiditWebhookEvent :exec
UPDATE didit_webhook_events
SET outcome = $2,
    processed_at = CURRENT_TIMESTAMP
WHERE event_id = $1;
