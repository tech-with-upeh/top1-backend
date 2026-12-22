package models

import (
	"encoding/json"
	"time"
	"uuid"
)

// Business verification statuses. The string values match the representative
// verification lifecycle: both are mapped from the same Didit status literals.
const (
	BusinessVerificationCreated      = RepresentativeVerificationCreated
	BusinessVerificationInProgress   = RepresentativeVerificationInProgress
	BusinessVerificationAwaitingUser = RepresentativeVerificationAwaitingUser
	BusinessVerificationInReview     = RepresentativeVerificationInReview
	BusinessVerificationApproved     = RepresentativeVerificationApproved
	BusinessVerificationDeclined     = RepresentativeVerificationDeclined
	BusinessVerificationResubmitted  = RepresentativeVerificationResubmitted
	BusinessVerificationAbandoned    = RepresentativeVerificationAbandoned
	BusinessVerificationExpired      = RepresentativeVerificationExpired
	BusinessVerificationKYCExpired   = RepresentativeVerificationKYCExpired
)

// BusinessVerificationSummary is the non-sensitive projection of a Didit KYB
// registry check.
type BusinessVerificationSummary struct {
	LegalName          string `json:"legal_name,omitempty"`
	RegistrationNumber string `json:"registration_number,omitempty"`
	CountryCode        string `json:"country_code,omitempty"`
	RegistryStatus     string `json:"registry_status,omitempty"`
	CompanyType        string `json:"company_type,omitempty"`
	IncorporationDate  string `json:"incorporation_date,omitempty"`
	RegisteredAddress  string `json:"registered_address,omitempty"`
	IsFromRegistry     *bool  `json:"is_from_registry,omitempty"`
	VerificationStatus string `json:"verification_status,omitempty"`
}

// BusinessVerification is the API representation of one tier-3 attempt.
type BusinessVerification struct {
	ID             uuid.UUID                    `json:"id"`
	ProfileID      uuid.UUID                    `json:"profile_id"`
	Provider       string                       `json:"provider"`
	Status         string                       `json:"status"`
	Summary        *BusinessVerificationSummary `json:"summary,omitempty"`
	FailureReason  *string                      `json:"failure_reason,omitempty"`
	ConsentGivenAt *time.Time                   `json:"consent_given_at,omitempty"`
	SubmittedAt    *time.Time                   `json:"submitted_at,omitempty"`
	DecidedAt      *time.Time                   `json:"decided_at,omitempty"`
	CreatedAt      time.Time                    `json:"created_at"`
	UpdatedAt      time.Time                    `json:"updated_at"`
}

// BusinessVerificationStart is returned when a KYB session is created or a
// live one is reused.
type BusinessVerificationStart struct {
	SessionID    string                `json:"session_id,omitempty"`
	URL          string                `json:"url,omitempty"`
	ExpiresAt    *time.Time            `json:"expires_at,omitempty"`
	Reused       bool                  `json:"reused"`
	Status       string                `json:"status"`
	Verification *BusinessVerification `json:"verification,omitempty"`
}

// BusinessVerificationSession is the internal record, including provider
// identifiers and the raw decision.
type BusinessVerificationSession struct {
	ID                uuid.UUID
	ProfileID         uuid.UUID
	UserID            uuid.UUID
	Provider          string
	ProviderSessionID *string
	SessionURL        *string
	Status            string
	ConsentGivenAt    *time.Time
	SubmittedAt       *time.Time
	DecidedAt         *time.Time
	LastEventAt       *time.Time
	Decision          json.RawMessage
	Summary           *BusinessVerificationSummary
	FailureReason     *string
	CreatedAt         time.Time
	UpdatedAt         time.Time
}
