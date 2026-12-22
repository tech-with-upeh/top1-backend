-- Campaigns and escrow awards (Phase 5).

-- name: CreateCampaign :one
INSERT INTO campaigns (
    id,
    owner_user_id,
    title,
    description,
    currency,
    budget_minor
)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING
    id,
    owner_user_id,
    title,
    description,
    currency,
    budget_minor,
    status,
    funded_minor,
    allocated_minor,
    refunded_minor,
    created_at,
    updated_at;

-- name: GetCampaignByID :one
SELECT
    id,
    owner_user_id,
    title,
    description,
    currency,
    budget_minor,
    status,
    funded_minor,
    allocated_minor,
    refunded_minor,
    created_at,
    updated_at
FROM campaigns
WHERE id = $1;

-- name: ListCampaignsByOwner :many
SELECT
    id,
    owner_user_id,
    title,
    description,
    currency,
    budget_minor,
    status,
    funded_minor,
    allocated_minor,
    refunded_minor,
    created_at,
    updated_at
FROM campaigns
WHERE owner_user_id = $1
ORDER BY created_at DESC
LIMIT $2 OFFSET $3;

-- name: MarkCampaignFunded :one
UPDATE campaigns
SET
    status = 'active',
    funded_minor = budget_minor,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = 'draft'
RETURNING
    id,
    owner_user_id,
    title,
    description,
    currency,
    budget_minor,
    status,
    funded_minor,
    allocated_minor,
    refunded_minor,
    created_at,
    updated_at;

-- name: ClaimCampaignRefund :one
UPDATE campaigns
SET
    status = 'refund_pending',
    refunded_minor = funded_minor - allocated_minor,
    updated_at = CURRENT_TIMESTAMP
WHERE campaigns.id = $1
  AND campaigns.status = 'active'
  AND NOT EXISTS (
    SELECT 1
    FROM campaign_awards
    WHERE campaign_awards.campaign_id = campaigns.id
      AND campaign_awards.status = 'pending'
  )
RETURNING
    id,
    owner_user_id,
    title,
    description,
    currency,
    budget_minor,
    status,
    funded_minor,
    allocated_minor,
    refunded_minor,
    created_at,
    updated_at;

-- name: MarkCampaignClosed :one
UPDATE campaigns
SET
    status = 'closed',
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status IN ('draft', 'refund_pending')
RETURNING
    id,
    owner_user_id,
    title,
    description,
    currency,
    budget_minor,
    status,
    funded_minor,
    allocated_minor,
    refunded_minor,
    created_at,
    updated_at;

-- name: IncrementCampaignAllocated :one
UPDATE campaigns
SET
    allocated_minor = allocated_minor + $2,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = 'active'
  AND allocated_minor + $2 <= funded_minor
RETURNING
    id,
    owner_user_id,
    title,
    description,
    currency,
    budget_minor,
    status,
    funded_minor,
    allocated_minor,
    refunded_minor,
    created_at,
    updated_at;

-- name: ReleaseCampaignAllocated :execrows
UPDATE campaigns
SET
    allocated_minor = allocated_minor - $2,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = 'active'
  AND allocated_minor >= $2;

-- Campaign awards.

-- name: CreateCampaignAward :one
INSERT INTO campaign_awards (
    id,
    campaign_id,
    creator_user_id,
    currency,
    amount_minor,
    idempotency_key
)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING
    id,
    campaign_id,
    creator_user_id,
    currency,
    amount_minor,
    status,
    idempotency_key,
    ledger_transaction_id,
    failure_reason,
    released_at,
    created_at,
    updated_at;

-- name: GetCampaignAwardByID :one
SELECT
    id,
    campaign_id,
    creator_user_id,
    currency,
    amount_minor,
    status,
    idempotency_key,
    ledger_transaction_id,
    failure_reason,
    released_at,
    created_at,
    updated_at
FROM campaign_awards
WHERE id = $1;

-- name: GetCampaignAwardByCampaignAndKey :one
SELECT
    id,
    campaign_id,
    creator_user_id,
    currency,
    amount_minor,
    status,
    idempotency_key,
    ledger_transaction_id,
    failure_reason,
    released_at,
    created_at,
    updated_at
FROM campaign_awards
WHERE campaign_id = $1
  AND idempotency_key = $2;

-- name: ListCampaignAwardsByCampaign :many
SELECT
    id,
    campaign_id,
    creator_user_id,
    currency,
    amount_minor,
    status,
    idempotency_key,
    ledger_transaction_id,
    failure_reason,
    released_at,
    created_at,
    updated_at
FROM campaign_awards
WHERE campaign_id = $1
ORDER BY created_at DESC
LIMIT $2 OFFSET $3;

-- name: MarkCampaignAwardReleased :one
UPDATE campaign_awards
SET
    status = 'released',
    ledger_transaction_id = $2,
    failure_reason = NULL,
    released_at = CURRENT_TIMESTAMP,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = 'pending'
RETURNING
    id,
    campaign_id,
    creator_user_id,
    currency,
    amount_minor,
    status,
    idempotency_key,
    ledger_transaction_id,
    failure_reason,
    released_at,
    created_at,
    updated_at;

-- name: MarkCampaignAwardFailed :execrows
UPDATE campaign_awards
SET
    status = 'failed',
    failure_reason = $2,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1
  AND status = 'pending';
