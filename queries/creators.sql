-- name: CreateProfile :one
INSERT INTO profiles (
    user_id,
    profile_type,
    display_name,
    country,
    timezone,
    status,
    onboarding_completed_at
)
VALUES (
    $1,
    'creator',
    $2,
    $3,
    $4,
    'pending_review',
    CURRENT_TIMESTAMP
)
RETURNING *;

-- name: CreateCreatorProfile :exec
INSERT INTO creator_profiles (
    profile_id,
    content_languages,
    niches,
    content_formats,
    audience_primary_country,
    audience_other_countries,
    audience_age_ranges
)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: CreateCreatorSocialAccount :exec
INSERT INTO creator_social_accounts (
    profile_id,
    platform,
    handle,
    profile_url,
    best_posts,
    niches,
    content_formats
)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: GetCreatorProfileByUserID :one
SELECT
    p.id,
    p.user_id,
    p.profile_type,
    p.display_name,
    p.bio,
    p.country,
    p.city,
    p.timezone,
    p.status,
    p.onboarding_completed_at,
    p.created_at,
    p.updated_at,

    c.content_languages,
    c.niches,
    c.content_formats,
    c.audience_primary_country,
    c.audience_other_countries,
    c.audience_age_ranges,
    c.availability_status,
    c.max_active_campaigns,
    c.turnaround_days,
    c.next_available,
    c.willing_to_travel,
    c.available_for_sponsored_posts,
    c.available_for_brand_ambassadorships,
    c.available_for_product_reviews,
    c.available_for_affiliate_campaigns,
    c.available_for_event_appearances,
    c.created_at AS creator_created_at,
    c.updated_at AS creator_updated_at
FROM profiles p
JOIN creator_profiles c ON c.profile_id = p.id
WHERE p.user_id = $1
  AND p.profile_type = 'creator';

-- name: UpdateProfileStatus :one
UPDATE profiles
SET status = $2,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
RETURNING *;

-- name: UpdateCreatorSocialAccountMetrics :exec
UPDATE creator_social_accounts
SET followers = $2,
    average_views = $3,
    engagement_rate = $4,
    metrics_source = $5,
    metrics_updated_at = $6,
    verified_at = $7,
    verification_method = $8,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1;

-- name: ListCreatorSocialAccounts :many
SELECT
    id,
    profile_id,
    platform,
    handle,
    profile_url,
    best_posts,
    niches,
    content_formats,
    followers,
    average_views,
    engagement_rate,
    metrics_source,
    metrics_updated_at,
    verified_at,
    verification_method,
    created_at,
    updated_at
FROM creator_social_accounts
WHERE profile_id = $1
ORDER BY created_at ASC;
