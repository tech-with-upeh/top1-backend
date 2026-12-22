package models

import (
	"time"
	"uuid"
)

const (
	CampaignStatusDraft         = "draft"
	CampaignStatusActive        = "active"
	CampaignStatusRefundPending = "refund_pending"
	CampaignStatusClosed        = "closed"

	CampaignAwardStatusPending  = "pending"
	CampaignAwardStatusReleased = "released"
	CampaignAwardStatusFailed   = "failed"
)

type Campaign struct {
	ID             uuid.UUID `json:"id"`
	OwnerUserID    uuid.UUID `json:"owner_user_id"`
	Title          string    `json:"title"`
	Description    string    `json:"description"`
	Currency       string    `json:"currency"`
	BudgetMinor    int64     `json:"budget_minor"`
	Status         string    `json:"status"`
	FundedMinor    int64     `json:"funded_minor"`
	AllocatedMinor int64     `json:"allocated_minor"`
	RefundedMinor  int64     `json:"refunded_minor"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type CampaignListResponse struct {
	Campaigns []Campaign `json:"campaigns"`
	Limit     int        `json:"limit"`
	Offset    int        `json:"offset"`
}

type CampaignAward struct {
	ID                  uuid.UUID  `json:"id"`
	CampaignID          uuid.UUID  `json:"campaign_id"`
	CreatorUserID       uuid.UUID  `json:"creator_user_id"`
	Currency            string     `json:"currency"`
	AmountMinor         int64      `json:"amount_minor"`
	Status              string     `json:"status"`
	LedgerTransactionID *uuid.UUID `json:"ledger_transaction_id,omitempty"`
	FailureReason       *string    `json:"failure_reason,omitempty"`
	ReleasedAt          *time.Time `json:"released_at,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`

	IdempotencyKey *string `json:"-"`
}

type CampaignAwardListResponse struct {
	Awards []CampaignAward `json:"awards"`
	Limit  int             `json:"limit"`
	Offset int             `json:"offset"`
}
