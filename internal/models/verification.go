package models

import (
	"encoding/json"
	"time"
	"uuid"
)

// Representative verification statuses. These mirror the states we persist;
// Didit's literal wire statuses are mapped onto them in the verification
// service.
const (
	RepresentativeVerificationCreated      = "created"
	RepresentativeVerificationInProgress   = "in_progress"
	RepresentativeVerificationAwaitingUser = "awaiting_user"
	RepresentativeVerificationInReview     = "in_review"
	RepresentativeVerificationApproved     = "approved"
	RepresentativeVerificationDeclined     = "declined"
	RepresentativeVerificationResubmitted  = "resubmitted"
	RepresentativeVerificationAbandoned    = "abandoned"
	RepresentativeVerificationExpired      = "expired"
	RepresentativeVerificationKYCExpired   = "kyc_expired"
)

// RepresentativeVerificationSummary is the non-sensitive projection of a
// Didit decision. The full decision stays in the database for audit and is
// never returned by the API.
type RepresentativeVerificationSummary struct {
	FullName        string   `json:"full_name,omitempty"`
	DateOfBirth     string   `json:"date_of_birth,omitempty"`
	Nationality     string   `json:"nationality,omitempty"`
	DocumentType    string   `json:"document_type,omitempty"`
	DocumentCountry string   `json:"document_country,omitempty"`
	DocumentLast4   string   `json:"document_last4,omitempty"`
	DocumentExpiry  string   `json:"document_expires_on,omitempty"`
	LivenessStatus  string   `json:"liveness_status,omitempty"`
	LivenessScore   *float64 `json:"liveness_score,omitempty"`
	FaceMatchStatus string   `json:"face_match_status,omitempty"`
	FaceMatchScore  *float64 `json:"face_match_score,omitempty"`
}

// RepresentativeVerification is the API representation of one tier-2 attempt.
type RepresentativeVerification struct {
	ID             uuid.UUID                          `json:"id"`
	ProfileID      uuid.UUID                          `json:"profile_id"`
	Provider       string                             `json:"provider"`
	Status         string                             `json:"status"`
	Summary        *RepresentativeVerificationSummary `json:"summary,omitempty"`
	FailureReason  *string                            `json:"failure_reason,omitempty"`
	ConsentGivenAt *time.Time                         `json:"consent_given_at,omitempty"`
	SubmittedAt    *time.Time                         `json:"submitted_at,omitempty"`
	DecidedAt      *time.Time                         `json:"decided_at,omitempty"`
	CreatedAt      time.Time                          `json:"created_at"`
	UpdatedAt      time.Time                          `json:"updated_at"`
}

// RepresentativeVerificationStart is returned when a session is created or
// reused. URL is empty when an existing approval was reused for another
// business.
type RepresentativeVerificationStart struct {
	SessionID    string                      `json:"session_id,omitempty"`
	URL          string                      `json:"url,omitempty"`
	ExpiresAt    *time.Time                  `json:"expires_at,omitempty"`
	Reused       bool                        `json:"reused"`
	Status       string                      `json:"status"`
	Verification *RepresentativeVerification `json:"verification,omitempty"`
}

// RepresentativeVerificationSession is the internal record. It carries
// provider identifiers and the raw decision that must never reach the API.
type RepresentativeVerificationSession struct {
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
	Summary           *RepresentativeVerificationSummary
	FailureReason     *string
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

type BusinessNextStep struct {
	Tier    int    `json:"tier"`
	Action  string `json:"action"`
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason,omitempty"`
}

type BusinessProfileSummary struct {
	VerificationTier           int                         `json:"verification_tier"`
	TierUpdatedAt              *time.Time                  `json:"tier_updated_at,omitempty"`
	RepresentativeVerifiedAt   *time.Time                  `json:"representative_verified_at,omitempty"`
	RepresentativeKYCExpiresAt *time.Time                  `json:"representative_kyc_expires_at,omitempty"`
	RepresentativeVerifiedBy   *uuid.UUID                  `json:"representative_verified_by,omitempty"`
	RepresentativeRole         *string                     `json:"representative_role,omitempty"`
	MemberRole                 string                      `json:"member_role,omitempty"`
	RepresentativeVerification *RepresentativeVerification `json:"representative_verification,omitempty"`
	BusinessVerifiedAt         *time.Time                  `json:"business_verified_at,omitempty"`
	BusinessVerifiedBy         *uuid.UUID                  `json:"business_verified_by,omitempty"`
	BusinessVerifiedRole       *string                     `json:"business_verified_role,omitempty"`
	BusinessLegalName          *string                     `json:"business_legal_name,omitempty"`
	BusinessRegistrationNumber *string                     `json:"business_registration_number,omitempty"`
	BusinessRegistryCountry    *string                     `json:"business_registry_country,omitempty"`
	BusinessRegistryStatus     *string                     `json:"business_registry_status,omitempty"`
	BusinessVerification       *BusinessVerification       `json:"business_verification,omitempty"`
	NextStep                   BusinessNextStep            `json:"next_step"`
}

// ProfileSummary is one entry in GET /profile.
type ProfileSummary struct {
	ID                    uuid.UUID               `json:"id"`
	ProfileType           string                  `json:"profile_type"`
	DisplayName           string                  `json:"display_name"`
	Country               string                  `json:"country"`
	City                  *string                 `json:"city,omitempty"`
	Status                string                  `json:"status"`
	OnboardingCompletedAt *time.Time              `json:"onboarding_completed_at,omitempty"`
	Business              *BusinessProfileSummary `json:"business,omitempty"`
	CreatedAt             time.Time               `json:"created_at"`
	UpdatedAt             time.Time               `json:"updated_at"`
}

type ProfileListResponse struct {
	Profiles []ProfileSummary `json:"profiles"`
}
