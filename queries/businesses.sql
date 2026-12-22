-- name: CreateBusinessProfile :one
INSERT INTO profiles (
    user_id,
    profile_type,
    display_name,
    bio,
    country,
    city,
    timezone,
    status,
    onboarding_completed_at
)
VALUES (
    $1,
    'business',
    $2,
    $3,
    $4,
    $5,
    $6,
    'active',
    CURRENT_TIMESTAMP
)
RETURNING *;

-- name: CreateBusinessDetails :exec
INSERT INTO business_profiles (
    profile_id,
    industry,
    business_type,
    website,
    company_size,
    contact_role,
    goals,
    target_primary_country,
    target_other_countries,
    target_age_ranges,
    target_languages,
    preferred_platforms,
    preferred_niches,
    preferred_content_formats
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14);

-- name: GetBusinessProfileByID :one
SELECT
    sqlc.embed(p),
    sqlc.embed(b)
FROM profiles p
JOIN business_profiles b ON b.profile_id = p.id
WHERE p.id = $1
  AND p.user_id = $2
  AND p.profile_type = 'business';

-- name: GetBusinessProfileForMember :one
SELECT
    sqlc.embed(p),
    sqlc.embed(b),
    m.role AS member_role
FROM profiles p
JOIN business_profiles b ON b.profile_id = p.id
JOIN business_members m
    ON m.profile_id = p.id
   AND m.user_id = $2
   AND m.status = 'active'
WHERE p.id = $1
  AND p.profile_type = 'business';

-- name: ListBusinessProfilesByUserID :many
SELECT
    sqlc.embed(p),
    sqlc.embed(b),
    COALESCE(
        m.role,
        CASE WHEN p.user_id = $1 THEN 'owner' END
    )::text AS member_role
FROM profiles p
JOIN business_profiles b ON b.profile_id = p.id
LEFT JOIN business_members m
    ON m.profile_id = p.id
   AND m.user_id = $1
   AND m.status = 'active'
WHERE p.profile_type = 'business'
  AND (p.user_id = $1 OR m.id IS NOT NULL)
ORDER BY p.created_at DESC;

