-- name: CreateBusinessOwnerMember :exec
INSERT INTO business_members (
    profile_id,
    user_id,
    email,
    role,
    status,
    joined_at
)
SELECT $1, u.id, u.email, 'owner', 'active', CURRENT_TIMESTAMP
FROM users u
WHERE u.id = $2
ON CONFLICT DO NOTHING;

-- name: CreateBusinessMember :one
INSERT INTO business_members (
    profile_id,
    user_id,
    email,
    role,
    status,
    invited_by,
    joined_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: GetBusinessMemberByID :one
SELECT *
FROM business_members
WHERE id = $1
  AND profile_id = $2
  AND status <> 'removed';

-- name: GetActiveBusinessMember :one
SELECT *
FROM business_members
WHERE profile_id = $1
  AND user_id = $2
  AND status = 'active';

-- name: GetBusinessMemberByEmail :one
SELECT *
FROM business_members
WHERE profile_id = $1
  AND lower(email) = lower($2)
  AND status <> 'removed';

-- name: ListBusinessMembers :many
SELECT *
FROM business_members
WHERE profile_id = $1
  AND status <> 'removed'
ORDER BY
    CASE role
        WHEN 'owner' THEN 0
        WHEN 'admin' THEN 1
        ELSE 2
    END,
    created_at;

-- name: AcceptBusinessMember :execrows
UPDATE business_members
SET user_id = $2,
    status = 'active',
    joined_at = CURRENT_TIMESTAMP,
    updated_at = CURRENT_TIMESTAMP
WHERE profile_id = $1
  AND lower(email) = lower($3)
  AND status = 'invited';

-- name: UpdateBusinessMemberRole :execrows
UPDATE business_members
SET role = $3,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND profile_id = $2
  AND status <> 'removed';

-- name: RemoveBusinessMember :execrows
UPDATE business_members
SET status = 'removed',
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND profile_id = $2
  AND status <> 'removed';

-- name: GetBusinessMemberRole :one
SELECT role
FROM business_members
WHERE profile_id = $1
  AND user_id = $2
  AND status = 'active';
