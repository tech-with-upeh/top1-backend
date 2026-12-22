package models

import (
	"sort"
	"time"
	"uuid"
)

// Creator review lifecycle states.
const (
	CreatorReviewFetching          = "fetching"
	CreatorReviewPendingReview     = "pending_review"
	CreatorReviewNeedsManualReview = "needs_manual_review"
	CreatorReviewApproved          = "approved"
	CreatorReviewRejected          = "rejected"

	CreatorDecisionSourceHuman = "human"
	CreatorDecisionSourceAuto  = "auto"

	// Creator size tiers derived from the largest verified account.
	CreatorTierNano  = "nano"
	CreatorTierMicro = "micro"
	CreatorTierMid   = "mid"
	CreatorTierMacro = "macro"
	CreatorTierMega  = "mega"

	// Per-account enrichment signal states.
	CreatorSignalStatusOK               = "ok"
	CreatorSignalStatusNotFound         = "not_found"
	CreatorSignalStatusPrivate          = "private"
	CreatorSignalStatusInsufficientData = "insufficient_data"
	CreatorSignalStatusError            = "error"
)

// CreatorReview is the full review record, including enrichment signals.
type CreatorReview struct {
	ID             uuid.UUID            `json:"id"`
	ProfileID      uuid.UUID            `json:"profile_id"`
	UserID         uuid.UUID            `json:"user_id"`
	Status         string               `json:"status"`
	Score          *int                 `json:"score,omitempty"`
	Tier           *string              `json:"tier,omitempty"`
	Signals        CreatorReviewSignals `json:"signals"`
	LastError      *string              `json:"last_error,omitempty"`
	FetchedAt      *time.Time           `json:"fetched_at,omitempty"`
	AutoDecideAt   *time.Time           `json:"auto_decide_at,omitempty"`
	DecidedAt      *time.Time           `json:"decided_at,omitempty"`
	DecisionSource *string              `json:"decision_source,omitempty"`
	DecidedBy      *uuid.UUID           `json:"decided_by,omitempty"`
	DecisionReason *string              `json:"decision_reason,omitempty"`
	CreatedAt      time.Time            `json:"created_at"`
	UpdatedAt      time.Time            `json:"updated_at"`
}

// CreatorReviewListItem is one row of the admin review queue.
type CreatorReviewListItem struct {
	ID                 uuid.UUID  `json:"id"`
	ProfileID          uuid.UUID  `json:"profile_id"`
	UserID             uuid.UUID  `json:"user_id"`
	Status             string     `json:"status"`
	Score              *int       `json:"score,omitempty"`
	Tier               *string    `json:"tier,omitempty"`
	LastError          *string    `json:"last_error,omitempty"`
	FetchedAt          *time.Time `json:"fetched_at,omitempty"`
	AutoDecideAt       *time.Time `json:"auto_decide_at,omitempty"`
	DecidedAt          *time.Time `json:"decided_at,omitempty"`
	DecisionSource     *string    `json:"decision_source,omitempty"`
	DecidedBy          *uuid.UUID `json:"decided_by,omitempty"`
	DecisionReason     *string    `json:"decision_reason,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
	ProfileDisplayName string     `json:"profile_display_name"`
	ProfileStatus      string     `json:"profile_status"`
	ProfileCountry     string     `json:"profile_country"`
}

// CreatorReviewList is the paginated admin review queue response.
type CreatorReviewList struct {
	Reviews []CreatorReviewListItem `json:"reviews"`
	Limit   int                     `json:"limit"`
	Offset  int                     `json:"offset"`
}

// CreatorReviewProfile is the profile summary embedded in review details.
type CreatorReviewProfile struct {
	ID                    uuid.UUID  `json:"id"`
	UserID                uuid.UUID  `json:"user_id"`
	DisplayName           string     `json:"display_name"`
	Country               string     `json:"country"`
	Status                string     `json:"status"`
	OnboardingCompletedAt *time.Time `json:"onboarding_completed_at,omitempty"`
	CreatedAt             time.Time  `json:"created_at"`
}

// CreatorReviewDetail is the admin detail view of one review.
type CreatorReviewDetail struct {
	Review         CreatorReview          `json:"review"`
	Profile        CreatorReviewProfile   `json:"profile"`
	SocialAccounts []CreatorSocialAccount `json:"social_accounts"`
}

// CreatorReviewView is the API response shape for an admin creator review.
// Unlike the internal storage model, signals.accounts is a stable array rather
// than a map keyed by internal social-account UUIDs.
type CreatorReviewView struct {
	ID             uuid.UUID                `json:"id"`
	ProfileID      uuid.UUID                `json:"profile_id"`
	UserID         uuid.UUID                `json:"user_id"`
	Status         string                   `json:"status"`
	Score          *int                     `json:"score,omitempty"`
	Tier           *string                  `json:"tier,omitempty"`
	Signals        CreatorReviewSignalsView `json:"signals"`
	LastError      *string                  `json:"last_error,omitempty"`
	FetchedAt      *time.Time               `json:"fetched_at,omitempty"`
	AutoDecideAt   *time.Time               `json:"auto_decide_at,omitempty"`
	DecidedAt      *time.Time               `json:"decided_at,omitempty"`
	DecisionSource *string                  `json:"decision_source,omitempty"`
	DecidedBy      *uuid.UUID               `json:"decided_by,omitempty"`
	DecisionReason *string                  `json:"decision_reason,omitempty"`
	CreatedAt      time.Time                `json:"created_at"`
	UpdatedAt      time.Time                `json:"updated_at"`
}

// CreatorReviewSignalsView is the normalized admin API signals shape.
type CreatorReviewSignalsView struct {
	Accounts       []CreatorAccountSignal `json:"accounts"`
	ScoreBreakdown *CreatorScoreBreakdown `json:"score_breakdown,omitempty"`
}

// CreatorReviewDetailView is the normalized admin API review detail shape.
type CreatorReviewDetailView struct {
	Review         CreatorReviewView      `json:"review"`
	Profile        CreatorReviewProfile   `json:"profile"`
	SocialAccounts []CreatorSocialAccount `json:"social_accounts"`
}

// CreatorReviewToView converts internal review storage to the API view.
func CreatorReviewToView(review *CreatorReview) CreatorReviewView {
	if review == nil {
		return CreatorReviewView{}
	}
	accounts := make([]CreatorAccountSignal, 0, len(review.Signals.Accounts))
	for _, account := range review.Signals.Accounts {
		accounts = append(accounts, account)
	}
	sort.Slice(accounts, func(i, j int) bool {
		if accounts[i].Platform != accounts[j].Platform {
			return accounts[i].Platform < accounts[j].Platform
		}
		if accounts[i].Handle != accounts[j].Handle {
			return accounts[i].Handle < accounts[j].Handle
		}
		return accounts[i].SocialAccountID.String() < accounts[j].SocialAccountID.String()
	})
	return CreatorReviewView{
		ID:        review.ID,
		ProfileID: review.ProfileID,
		UserID:    review.UserID,
		Status:    review.Status,
		Score:     review.Score,
		Tier:      review.Tier,
		Signals: CreatorReviewSignalsView{
			Accounts:       accounts,
			ScoreBreakdown: review.Signals.ScoreBreakdown,
		},
		LastError:      review.LastError,
		FetchedAt:      review.FetchedAt,
		AutoDecideAt:   review.AutoDecideAt,
		DecidedAt:      review.DecidedAt,
		DecisionSource: review.DecisionSource,
		DecidedBy:      review.DecidedBy,
		DecisionReason: review.DecisionReason,
		CreatedAt:      review.CreatedAt,
		UpdatedAt:      review.UpdatedAt,
	}
}

// CreatorReviewDetailToView converts internal detail storage to the API view.
func CreatorReviewDetailToView(detail *CreatorReviewDetail) CreatorReviewDetailView {
	if detail == nil {
		return CreatorReviewDetailView{}
	}
	socialAccounts := detail.SocialAccounts
	if socialAccounts == nil {
		socialAccounts = []CreatorSocialAccount{}
	}
	return CreatorReviewDetailView{
		Review:         CreatorReviewToView(&detail.Review),
		Profile:        detail.Profile,
		SocialAccounts: socialAccounts,
	}
}

// CreatorReviewState is the creator-facing summary attached to their profile.
type CreatorReviewState struct {
	Status       string     `json:"status"`
	Tier         *string    `json:"tier,omitempty"`
	AutoDecideAt *time.Time `json:"auto_decide_at,omitempty"`
	DecidedAt    *time.Time `json:"decided_at,omitempty"`
}

// CreatorReviewSignals is the JSONB snapshot stored on a review. Accounts is
// keyed by creator_social_accounts.id so retries can skip already-fetched
// accounts and never spend credits twice.
type CreatorReviewSignals struct {
	Accounts       map[string]CreatorAccountSignal `json:"accounts,omitempty"`
	ScoreBreakdown *CreatorScoreBreakdown          `json:"score_breakdown,omitempty"`
}

// CreatorAccountSignal is the stored result of enriching one social account.
type CreatorAccountSignal struct {
	SocialAccountID uuid.UUID                      `json:"social_account_id"`
	Platform        string                         `json:"platform"`
	Handle          string                         `json:"handle"`
	Status          string                         `json:"status"`
	Error           string                         `json:"error,omitempty"`
	FetchedAt       *time.Time                     `json:"fetched_at,omitempty"`
	Profile         *CreatorAccountProfileSnapshot `json:"profile,omitempty"`
	Posts           []CreatorPostSnapshot          `json:"posts,omitempty"`
	AverageViews    *int64                         `json:"average_views,omitempty"`
	EngagementRate  *float64                       `json:"engagement_rate,omitempty"`
	MeasuredPosts   int                            `json:"measured_posts,omitempty"`
}

// CreatorAccountProfileSnapshot is the normalized provider profile data.
type CreatorAccountProfileSnapshot struct {
	Username       string     `json:"username"`
	Platform       string     `json:"platform"`
	Verified       bool       `json:"verified"`
	Private        bool       `json:"private,omitempty"`
	Followers      *int64     `json:"followers,omitempty"`
	FollowersExact *bool      `json:"followers_exact,omitempty"`
	Videos         *int64     `json:"videos,omitempty"`
	PlatformID     *string    `json:"platform_account_id,omitempty"`
	FetchedAt      *time.Time `json:"fetched_at,omitempty"`
}

// CreatorPostSnapshot is one recent post's public counters.
type CreatorPostSnapshot struct {
	ID          string     `json:"id,omitempty"`
	URL         string     `json:"url,omitempty"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
	Views       *int64     `json:"views,omitempty"`
	Likes       *int64     `json:"likes,omitempty"`
	Comments    *int64     `json:"comments,omitempty"`
	Shares      *int64     `json:"shares,omitempty"`
	LikesHidden bool       `json:"likes_hidden,omitempty"`
}

// CreatorScoreBreakdown explains how a review score was computed.
type CreatorScoreBreakdown struct {
	FollowersScore  float64 `json:"followers_score"`
	ViewsScore      float64 `json:"views_score"`
	EngagementScore float64 `json:"engagement_score"`
	Total           int     `json:"total"`
	TotalFollowers  int64   `json:"total_followers"`
	AverageViews    int64   `json:"average_views"`
	EngagementRate  float64 `json:"engagement_rate"`
	Partial         bool    `json:"partial,omitempty"`
}
