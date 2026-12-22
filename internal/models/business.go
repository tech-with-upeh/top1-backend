package models

import (
	"time"
	"uuid"
)

const (
	BusinessTierOnboarded              = 1
	BusinessTierRepresentativeVerified = 2
	BusinessTierLegallyVerified        = 3
)

type BusinessOnboarding struct {
	DisplayName    string
	Country        string
	City           *string
	Timezone       string
	Description    *string
	Industry       string
	BusinessType   string
	Website        *string
	CompanySize    string
	ContactRole    *string
	Goals          []string
	TargetAudience *BusinessTargetAudience

	PreferredPlatforms      []string
	PreferredNiches         []string
	PreferredContentFormats []string
}

type BusinessTargetAudience struct {
	PrimaryCountry string   `json:"primary_country"`
	OtherCountries []string `json:"other_countries"`
	AgeRanges      []string `json:"age_ranges"`
	Languages      []string `json:"languages"`
}

type BusinessProfile struct {
	ID                    uuid.UUID  `json:"id"`
	ProfileType           string     `json:"profile_type"`
	DisplayName           string     `json:"display_name"`
	Bio                   *string    `json:"bio,omitempty"`
	Country               string     `json:"country"`
	City                  *string    `json:"city,omitempty"`
	Timezone              string     `json:"timezone"`
	Status                string     `json:"status"`
	OnboardingCompletedAt *time.Time `json:"onboarding_completed_at,omitempty"`

	VerificationTier           int        `json:"verification_tier"`
	TierUpdatedAt              *time.Time `json:"tier_updated_at,omitempty"`
	RepresentativeVerifiedAt   *time.Time `json:"representative_verified_at,omitempty"`
	RepresentativeKYCExpiresAt *time.Time `json:"representative_kyc_expires_at,omitempty"`
	RepresentativeVerifiedBy   *uuid.UUID `json:"representative_verified_by,omitempty"`
	RepresentativeRole         *string    `json:"representative_role,omitempty"`
	MemberRole                 string     `json:"member_role,omitempty"`

	BusinessVerifiedAt         *time.Time `json:"business_verified_at,omitempty"`
	BusinessVerifiedBy         *uuid.UUID `json:"business_verified_by,omitempty"`
	BusinessVerifiedRole       *string    `json:"business_verified_role,omitempty"`
	BusinessLegalName          *string    `json:"business_legal_name,omitempty"`
	BusinessRegistrationNumber *string    `json:"business_registration_number,omitempty"`
	BusinessRegistryCountry    *string    `json:"business_registry_country,omitempty"`
	BusinessRegistryStatus     *string    `json:"business_registry_status,omitempty"`

	Industry     string   `json:"industry"`
	BusinessType string   `json:"business_type"`
	Website      *string  `json:"website,omitempty"`
	CompanySize  string   `json:"company_size"`
	ContactRole  *string  `json:"contact_role,omitempty"`
	Goals        []string `json:"goals"`

	TargetAudience *BusinessTargetAudience `json:"target_audience,omitempty"`
	Preferences    BusinessPreferences     `json:"preferences"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type BusinessPreferences struct {
	Platforms      []string `json:"platforms"`
	Niches         []string `json:"niches"`
	ContentFormats []string `json:"content_formats"`
}
