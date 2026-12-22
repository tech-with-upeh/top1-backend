-- name: CreateCreatorReview :one
INSERT INTO creator_reviews (profile_id, user_id, status)
VALUES ($1, $2, 'fetching')
RETURNING *;

-- name: GetCreatorReviewByID :one
SELECT * FROM creator_reviews WHERE id = $1;

-- name: GetLatestCreatorReviewByProfileID :one
SELECT * FROM creator_reviews
WHERE profile_id = $1
ORDER BY created_at DESC
LIMIT 1;

-- name: GetActiveCreatorReviewByProfileID :one
SELECT * FROM creator_reviews
WHERE profile_id = $1
  AND status IN ('fetching', 'pending_review', 'needs_manual_review')
ORDER BY created_at DESC
LIMIT 1;

-- name: UpdateCreatorReviewSignals :exec
UPDATE creator_reviews
SET signals = $2,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = 'fetching';

-- name: SetCreatorReviewLastError :exec
UPDATE creator_reviews
SET last_error = $2,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = 'fetching';

-- name: CompleteCreatorReviewEnrichment :one
UPDATE creator_reviews
SET status = $2,
    score = $3,
    tier = $4,
    signals = $5,
    last_error = $6,
    fetched_at = $7,
    auto_decide_at = $8,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = 'fetching'
RETURNING *;

-- name: FlagCreatorReviewForManualReview :one
UPDATE creator_reviews
SET status = 'needs_manual_review',
    auto_decide_at = NULL,
    last_error = $2,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = 'pending_review'
RETURNING *;

-- name: DecideCreatorReviewByHuman :one
UPDATE creator_reviews
SET status = $2,
    decided_at = CURRENT_TIMESTAMP,
    decision_source = 'human',
    decided_by = $3,
    decision_reason = $4,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status IN ('pending_review', 'needs_manual_review')
RETURNING *;

-- name: AutoDecideCreatorReview :one
UPDATE creator_reviews
SET status = $2,
    decided_at = CURRENT_TIMESTAMP,
    decision_source = 'auto',
    decided_by = NULL,
    decision_reason = $3,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = 'pending_review'
  AND auto_decide_at IS NOT NULL
  AND auto_decide_at <= CURRENT_TIMESTAMP
RETURNING *;

-- name: ListCreatorReviews :many
SELECT
    r.*,
    p.display_name AS profile_display_name,
    p.status AS profile_status,
    p.country AS profile_country
FROM creator_reviews r
JOIN profiles p ON p.id = r.profile_id
WHERE (sqlc.narg('status')::text IS NULL OR r.status = sqlc.narg('status'))
ORDER BY
    CASE WHEN r.status = 'pending_review' THEN 0 ELSE 1 END,
    r.auto_decide_at ASC NULLS LAST,
    r.created_at DESC
LIMIT $1 OFFSET $2;

-- name: ListOverdueCreatorReviews :many
SELECT * FROM creator_reviews
WHERE status = 'pending_review'
  AND auto_decide_at IS NOT NULL
  AND auto_decide_at <= CURRENT_TIMESTAMP
ORDER BY auto_decide_at ASC
LIMIT $1;

-- name: ListStaleFetchingCreatorReviews :many
SELECT * FROM creator_reviews
WHERE status = 'fetching'
  AND updated_at <= CURRENT_TIMESTAMP - make_interval(secs => $1::double precision)
ORDER BY updated_at ASC
LIMIT $2;

-- name: GetCreatorReviewProfileByID :one
SELECT
    id,
    user_id,
    display_name,
    country,
    status,
    onboarding_completed_at,
    created_at
FROM profiles
WHERE id = $1
  AND profile_type = 'creator';
