-- name: CreateUser :one
INSERT INTO users (
    first_name,
    last_name,
    email,
    password_hash,
    phone_number,
    nationality,
    active,
    verified
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING
    id,
    first_name,
    last_name,
    email,
    password_hash,
    phone_number,
    nationality,
    active,
    verified,
    created_at,
    updated_at;


-- name: CreateEmailVerification :exec
INSERT INTO email_verifications (
    user_id,
    otp_hash,
    token_hash,
    expires_at
)
VALUES ($1, $2, $3, $4);


-- name: GetEmailVerificationByUserID :one
SELECT
    id,
    user_id,
    otp_hash,
    token_hash,
    expires_at,
    verified_at,
    attempts,
    locked_until,
    created_at
FROM email_verifications
WHERE user_id = $1;


-- name: GetUserByEmail :one
SELECT
    id,
    first_name,
    last_name,
    email,
    password_hash,
    phone_number,
    nationality,
    active,
    verified,
    created_at,
    updated_at
FROM users
WHERE lower(email) = lower($1);


-- name: GetUserByID :one
SELECT
    id,
    first_name,
    last_name,
    email,
    password_hash,
    phone_number,
    nationality,
    active,
    verified,
    created_at,
    updated_at
FROM users
WHERE id = $1;


-- name: MarkEmailVerified :one
UPDATE email_verifications
SET verified_at = CURRENT_TIMESTAMP
WHERE user_id = $1
  AND verified_at IS NULL
  AND expires_at > CURRENT_TIMESTAMP
  AND (locked_until IS NULL OR locked_until <= CURRENT_TIMESTAMP)
RETURNING id;


-- name: IncrementVerificationAttempts :one
UPDATE email_verifications
SET
    attempts = attempts + 1,
    locked_until = CASE
        WHEN attempts + 1 >= $2 THEN CURRENT_TIMESTAMP + INTERVAL '15 minutes'
        ELSE locked_until
    END
WHERE user_id = $1
RETURNING attempts, locked_until;


-- name: UpdateEmailVerification :one
UPDATE email_verifications
SET
    otp_hash = $2,
    token_hash = $3,
    expires_at = $4,
    verified_at = NULL,
    attempts = 0,
    locked_until = NULL,
    created_at = CURRENT_TIMESTAMP
WHERE user_id = $1
RETURNING id::text;


-- name: ActivateVerifiedUser :exec
UPDATE users
SET
    verified = TRUE,
    active = TRUE,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1;


-- name: UpdateUserPassword :exec
UPDATE users
SET
    password_hash = $2,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1;


-- name: ClaimWelcomeEmail :one
UPDATE users
SET welcome_email_sent_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND welcome_email_sent_at IS NULL
RETURNING id;


-- name: ReleaseWelcomeEmail :exec
UPDATE users
SET welcome_email_sent_at = NULL
WHERE id = $1;


-- name: CreateRefreshToken :exec
INSERT INTO refresh_tokens (
    user_id,
    token_hash,
    family_id,
    expires_at
)
VALUES ($1, $2, $3, $4);


-- name: RevokeRefreshToken :one
UPDATE refresh_tokens
SET revoked_at = CURRENT_TIMESTAMP
WHERE user_id = $1
  AND token_hash = $2
  AND revoked_at IS NULL
  AND expires_at > CURRENT_TIMESTAMP
RETURNING id;


-- name: GetRefreshTokenByHash :one
SELECT
    id,
    family_id,
    revoked_at,
    expires_at
FROM refresh_tokens
WHERE user_id = $1
  AND token_hash = $2;


-- name: RevokeRefreshTokenFamily :execrows
UPDATE refresh_tokens
SET revoked_at = CURRENT_TIMESTAMP
WHERE family_id = $1
  AND revoked_at IS NULL;


-- name: RevokeAllRefreshTokensForUser :execrows
UPDATE refresh_tokens
SET revoked_at = CURRENT_TIMESTAMP
WHERE user_id = $1
  AND revoked_at IS NULL;


-- name: InsertRefreshToken :exec
INSERT INTO refresh_tokens (
    user_id,
    token_hash,
    family_id,
    expires_at
)
VALUES ($1, $2, $3, $4);


-- name: RevokeRefreshTokenByHash :execrows
UPDATE refresh_tokens
SET revoked_at = CURRENT_TIMESTAMP
WHERE user_id = $1
  AND token_hash = $2
  AND revoked_at IS NULL;


-- name: CreatePasswordReset :one
INSERT INTO password_resets (
    user_id,
    token_hash,
    expires_at
)
VALUES ($1, $2, $3)
RETURNING id;


-- name: GetPasswordResetByTokenHash :one
SELECT
    id,
    user_id,
    expires_at,
    used_at,
    created_at
FROM password_resets
WHERE token_hash = $1
ORDER BY created_at DESC
LIMIT 1;


-- name: MarkPasswordResetUsed :exec
UPDATE password_resets
SET used_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND used_at IS NULL;

-- name: ConsumePasswordReset :one
UPDATE password_resets
SET used_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND used_at IS NULL
  AND expires_at > CURRENT_TIMESTAMP
RETURNING id;


-- name: RevokeUnusedPasswordResetsForUser :execrows
UPDATE password_resets
SET used_at = CURRENT_TIMESTAMP
WHERE user_id = $1
  AND used_at IS NULL;

-- name: ClaimEmailDelivery :execrows
INSERT INTO email_deliveries (
    idempotency_key,
    email_type,
    recipient,
    status,
    claim_token,
    claimed_at
)
VALUES (
    $1,
    $2,
    $3,
    'processing',
    $4,
    CURRENT_TIMESTAMP
)
ON CONFLICT (idempotency_key)
DO UPDATE SET
    status = 'processing',
    claim_token = EXCLUDED.claim_token,
    claimed_at = CURRENT_TIMESTAMP,
    last_error = NULL
WHERE
    email_deliveries.status = 'pending'
    OR (
        email_deliveries.status = 'processing'
        AND email_deliveries.claimed_at < CURRENT_TIMESTAMP - INTERVAL '5 minutes'
    );

-- name: GetEmailDeliveryStatus :one
SELECT status
FROM email_deliveries
WHERE idempotency_key = $1;

-- name: MarkEmailDeliverySent :execrows
UPDATE email_deliveries
SET
    status = 'sent',
    sent_at = CURRENT_TIMESTAMP,
    claimed_at = NULL,
    claim_token = NULL,
    last_error = NULL
WHERE idempotency_key = $1
  AND status = 'processing'
  AND claim_token = $2;

-- name: ReleaseEmailDeliveryClaim :execrows
UPDATE email_deliveries
SET
    status = 'pending',
    claimed_at = NULL,
    claim_token = NULL,
    last_error = $3
WHERE idempotency_key = $1
  AND status = 'processing'
  AND claim_token = $2;

-- name: DeleteExpiredRefreshTokens :execrows
DELETE FROM refresh_tokens
WHERE expires_at < CURRENT_TIMESTAMP - INTERVAL '30 days';

-- name: DeleteStaleEmailVerifications :execrows
DELETE FROM email_verifications
WHERE expires_at < CURRENT_TIMESTAMP - INTERVAL '30 days';

-- name: DeleteOldEmailDeliveries :execrows
DELETE FROM email_deliveries
WHERE status = 'sent'
  AND created_at < CURRENT_TIMESTAMP - INTERVAL '30 days';

-- name: DeleteExpiredPasswordResets :execrows
DELETE FROM password_resets
WHERE expires_at < CURRENT_TIMESTAMP - INTERVAL '30 days';
