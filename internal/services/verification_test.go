package services

import (
	"encoding/json"
	"testing"

	"top1/internal/models"
	"top1/internal/services/didit"
)

func TestMapDiditStatus(t *testing.T) {
	cases := map[string]string{
		"Not Started":   models.RepresentativeVerificationCreated,
		"In Progress":   models.RepresentativeVerificationInProgress,
		"Awaiting User": models.RepresentativeVerificationAwaitingUser,
		"In Review":     models.RepresentativeVerificationInReview,
		"Approved":      models.RepresentativeVerificationApproved,
		"Declined":      models.RepresentativeVerificationDeclined,
		"Resubmitted":   models.RepresentativeVerificationResubmitted,
		"Abandoned":     models.RepresentativeVerificationAbandoned,
		"Expired":       models.RepresentativeVerificationExpired,
		"Kyc Expired":   models.RepresentativeVerificationKYCExpired,
	}

	for literal, expected := range cases {
		got, known := mapDiditStatus(literal)
		if !known {
			t.Fatalf("status %q should be known", literal)
		}
		if got != expected {
			t.Fatalf("status %q mapped to %q, want %q", literal, got, expected)
		}
	}

	if _, known := mapDiditStatus("approved"); known {
		t.Fatal("status comparison must stay case-sensitive")
	}

	if _, known := mapDiditStatus("Unknown"); known {
		t.Fatal("unknown statuses must not be mapped")
	}
}

func TestBuildSummaryMasksDocumentNumber(t *testing.T) {
	decision := &didit.Decision{
		IDVerifications: []didit.IDVerification{{
			FirstName:      "Ada",
			LastName:       "Lovelace",
			DocumentType:   "PASSPORT",
			DocumentNumber: "A123456789",
			DateOfBirth:    "1990-01-01",
			Nationality:    "NG",
			ExpirationDate: "2031-05-04",
			IssuingState:   "NG",
		}},
		LivenessChecks: []didit.LivenessCheck{{
			Status: "Approved",
			Score:  floatPointer(98.0),
		}},
		FaceMatches: []didit.FaceMatch{{
			Status: "Approved",
			Score:  floatPointer(97),
		}},
	}

	summary := buildSummary(decision)

	if summary.FullName != "Ada Lovelace" {
		t.Fatalf("unexpected full name: %q", summary.FullName)
	}

	if summary.DocumentLast4 != "6789" {
		t.Fatalf("document number was not masked: %q", summary.DocumentLast4)
	}

	if summary.LivenessScore == nil || *summary.LivenessScore != 98 {
		t.Fatalf("unexpected liveness score: %v", summary.LivenessScore)
	}

	if summary.DocumentExpiry != "2031-05-04" {
		t.Fatalf("unexpected document expiry: %q", summary.DocumentExpiry)
	}
}

func TestIsRegression(t *testing.T) {
	cases := []struct {
		current string
		next    string
		want    bool
	}{
		{models.RepresentativeVerificationApproved, models.RepresentativeVerificationApproved, false},
		{models.RepresentativeVerificationApproved, models.RepresentativeVerificationInProgress, true},
		{models.RepresentativeVerificationApproved, models.RepresentativeVerificationKYCExpired, true},
		{models.RepresentativeVerificationInProgress, models.RepresentativeVerificationApproved, false},
		{models.RepresentativeVerificationDeclined, models.RepresentativeVerificationInReview, false},
	}

	for _, testCase := range cases {
		if got := isRegression(testCase.current, testCase.next); got != testCase.want {
			t.Fatalf(
				"isRegression(%q, %q) = %v, want %v",
				testCase.current, testCase.next, got, testCase.want,
			)
		}
	}
}

func TestBuildSummaryFallsBackToFullName(t *testing.T) {
	summary := buildSummary(&didit.Decision{
		IDVerifications: []didit.IDVerification{{FullName: "Ada Lovelace"}},
	})

	if summary.FullName != "Ada Lovelace" {
		t.Fatalf("unexpected full name: %q", summary.FullName)
	}
}

func TestDocumentExpiry(t *testing.T) {
	decision := &didit.Decision{
		IDVerifications: []didit.IDVerification{{
			ExpirationDate: "2030-12-31",
		}},
	}

	expiry := documentExpiry(decision)
	if expiry == nil || expiry.Year() != 2030 {
		t.Fatalf("unexpected expiry: %v", expiry)
	}

	if documentExpiry(&didit.Decision{}) != nil {
		t.Fatal("expected nil when the document has no expiry")
	}

	if documentExpiry(&didit.Decision{
		IDVerifications: []didit.IDVerification{{ExpirationDate: "not a date"}},
	}) != nil {
		t.Fatal("expected nil for unparseable dates")
	}
}

func floatPointer(value float64) *float64 {
	return &value
}

func TestBuildBusinessSummary(t *testing.T) {
	decision := &didit.Decision{
		RegistryChecks: []didit.RegistryCheck{{
			Status: "Approved",
			Company: &didit.RegistryCompany{
				CompanyName:        "Ada Kitchen Ltd",
				RegistrationNumber: "RC-1234567",
				CountryCode:        "NGA",
				RegistryStatus:     "active",
				CompanyType:        "Private Limited Company",
				IncorporationDate:  "2020-04-01",
				RegisteredAddress:  "Lagos, Nigeria",
				IsFromRegistry:     true,
				VerificationStatus: "verified",
			},
		}},
	}

	summary := buildBusinessSummary(decision)

	if summary.LegalName != "Ada Kitchen Ltd" {
		t.Fatalf("unexpected legal name: %q", summary.LegalName)
	}
	if summary.RegistrationNumber != "RC-1234567" {
		t.Fatalf("unexpected registration number: %q", summary.RegistrationNumber)
	}
	if summary.CountryCode != "NGA" || summary.RegistryStatus != "active" {
		t.Fatalf("unexpected registry fields: %#v", summary)
	}
	if summary.IsFromRegistry == nil || !*summary.IsFromRegistry || summary.VerificationStatus != "verified" {
		t.Fatalf("unexpected verification flags: %#v", summary)
	}
}

func TestBuildBusinessSummaryWithoutRegistryCheck(t *testing.T) {
	summary := buildBusinessSummary(&didit.Decision{})
	if summary == nil {
		t.Fatal("expected a non-nil summary")
	}
	if summary.LegalName != "" || summary.IsFromRegistry != nil {
		t.Fatalf("expected empty summary, got %#v", summary)
	}
	if buildBusinessSummary(nil) == nil {
		t.Fatal("expected a non-nil summary for nil decision")
	}
}

func TestWebhookTier(t *testing.T) {
	cases := []struct {
		metadata map[string]any
		want     int
	}{
		{map[string]any{"tier": float64(3)}, 3},
		{map[string]any{"tier": float64(2)}, 2},
		{map[string]any{"tier": "3"}, 3},
		{map[string]any{"tier": json.Number("3")}, 3},
		{map[string]any{}, 0},
		{nil, 0},
		{map[string]any{"tier": "nope"}, 0},
	}

	for _, testCase := range cases {
		if got := webhookTier(testCase.metadata); got != testCase.want {
			t.Fatalf("webhookTier(%#v) = %d, want %d", testCase.metadata, got, testCase.want)
		}
	}
}

func TestBuildBusinessSummaryDeclineReasonFromRegistryWarning(t *testing.T) {
	decision := &didit.Decision{
		RegistryChecks: []didit.RegistryCheck{{
			Warnings: []json.RawMessage{
				json.RawMessage(`{"code":"KYB_COMPANY_NOT_FOUND","message":"Company not found in registry"}`),
			},
		}},
	}

	if got := declineReason(decision); got != "Company not found in registry" {
		t.Fatalf("unexpected decline reason: %q", got)
	}
}
