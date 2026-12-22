package models

import (
	"time"
	"uuid"
)

type CreatorOnboarding struct {
	DisplayName      string
	Country          string
	Timezone         string
	ContentLanguages []string
	Niches           []string
	ContentFormats   []string
	SocialAccounts   []CreatorSocialAccountInput
	Audience         *CreatorAudience
}

type CreatorSocialAccountInput struct {
	Platform       string
	Handle         string
	ProfileURL     string
	BestPosts      []string
	Niches         []string
	ContentFormats []string
}

type CreatorAudience struct {
	PrimaryCountry string   `json:"primary_country,omitempty"`
	OtherCountries []string `json:"other_countries"`
	AgeRanges      []string `json:"age_ranges"`
}

type CreatorProfile struct {
	ID                    uuid.UUID              `json:"id"`
	ProfileType           string                 `json:"profile_type"`
	DisplayName           string                 `json:"display_name"`
	Bio                   *string                `json:"bio,omitempty"`
	Country               string                 `json:"country"`
	City                  *string                `json:"city,omitempty"`
	Timezone              string                 `json:"timezone"`
	Status                string                 `json:"status"`
	OnboardingCompletedAt *time.Time             `json:"onboarding_completed_at,omitempty"`
	ContentLanguages      []string               `json:"content_languages"`
	Niches                []string               `json:"niches"`
	ContentFormats        []string               `json:"content_formats"`
	Audience              *CreatorAudience       `json:"audience,omitempty"`
	SocialAccounts        []CreatorSocialAccount `json:"social_accounts"`
	Availability          CreatorAvailability    `json:"availability"`
	Preferences           CreatorPreferences     `json:"preferences"`
	Review                *CreatorReviewState    `json:"review,omitempty"`
	CreatedAt             time.Time              `json:"created_at"`
	UpdatedAt             time.Time              `json:"updated_at"`
}

type CreatorSocialAccount struct {
	ID                 uuid.UUID  `json:"id"`
	Platform           string     `json:"platform"`
	Handle             string     `json:"handle"`
	ProfileURL         string     `json:"profile_url"`
	BestPosts          []string   `json:"best_posts"`
	Niches             []string   `json:"niches"`
	ContentFormats     []string   `json:"content_formats"`
	Followers          *int64     `json:"followers,omitempty"`
	AverageViews       *int64     `json:"average_views,omitempty"`
	EngagementRate     *float64   `json:"engagement_rate,omitempty"`
	MetricsSource      *string    `json:"metrics_source,omitempty"`
	MetricsUpdatedAt   *time.Time `json:"metrics_updated_at,omitempty"`
	VerifiedAt         *time.Time `json:"verified_at,omitempty"`
	VerificationMethod *string    `json:"verification_method,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

type CreatorAvailability struct {
	Status             string     `json:"status"`
	MaxActiveCampaigns int32      `json:"max_active_campaigns"`
	TurnaroundDays     int32      `json:"turnaround_days"`
	NextAvailable      *time.Time `json:"next_available,omitempty"`
	WillingToTravel    bool       `json:"willing_to_travel"`
}

type CreatorPreferences struct {
	SponsoredPosts       bool `json:"sponsored_posts"`
	BrandAmbassadorships bool `json:"brand_ambassadorships"`
	ProductReviews       bool `json:"product_reviews"`
	AffiliateCampaigns   bool `json:"affiliate_campaigns"`
	EventAppearances     bool `json:"event_appearances"`
}
