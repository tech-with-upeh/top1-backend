package mail

import (
	"strings"
	"testing"
)

func TestRenderVerificationEmail(t *testing.T) {
	body, err := RenderVerificationEmail(VerificationEmailData{
		FirstName:       "Ada",
		OTP:             "123456",
		VerificationURL: "https://example.com/verify",
	})
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	for _, want := range []string{"Ada", "123456", "30 minutes", "https://example.com/verify"} {
		if !strings.Contains(body, want) {
			t.Fatalf("verification email missing %q", want)
		}
	}
}

func TestRenderPasswordResetEmail(t *testing.T) {
	body, err := RenderPasswordResetEmail(PasswordResetEmailData{
		FirstName: "Ada",
		ResetURL:  "https://example.com/reset?token=abc",
	})
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	for _, want := range []string{"Ada", "30 minutes", "https://example.com/reset?token=abc"} {
		if !strings.Contains(body, want) {
			t.Fatalf("password reset email missing %q", want)
		}
	}
}

func TestRenderWelcomeEmail(t *testing.T) {
	body, err := RenderWelcomeEmail(WelcomeEmailData{
		FirstName:   "Ada",
		IdentityURL: "https://example.com/verify-identity",
		CreatorURL:  "https://example.com/creator/onboarding",
		BusinessURL: "https://example.com/business/onboarding",
	})
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	for _, want := range []string{
		"Ada",
		"Verify your identity",
		"Creator profile",
		"Business profile",
		"https://example.com/verify-identity",
		"https://example.com/creator/onboarding",
		"https://example.com/business/onboarding",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("welcome email missing %q", want)
		}
	}
}

func TestRenderBusinessApplicationReceivedEmail(t *testing.T) {
	body, err := RenderBusinessApplicationReceivedEmail(
		BusinessApplicationReceivedEmailData{
			FirstName:   "Ada",
			DisplayName: "Ada Kitchen",
			ReferenceID: "8e376930-aa0b-4a43-b82d-0fac1e2c28ed",
			ProfileURL:  "https://example.com/business/8e376930-aa0b-4a43-b82d-0fac1e2c28ed",
		},
	)
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	for _, want := range []string{
		"Ada",
		"Ada Kitchen",
		"Tier 1",
		"Tier 2",
		"Tier 3",
		"higher campaign limits",
		"8e376930-aa0b-4a43-b82d-0fac1e2c28ed",
		"https://example.com/business/8e376930-aa0b-4a43-b82d-0fac1e2c28ed",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("business application email missing %q", want)
		}
	}
}

func TestRenderRepresentativeVerificationApprovedEmail(t *testing.T) {
	body, err := RenderRepresentativeVerificationApprovedEmail(RepresentativeVerificationEmailData{
		FirstName:    "Ada",
		DisplayName:  "Ada Kitchen",
		DashboardURL: "https://example.com/business/8e376930",
	})
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	for _, want := range []string{
		"Ada",
		"Ada Kitchen",
		"Tier 2",
		"https://example.com/business/8e376930",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("approved email missing %q", want)
		}
	}
}

func TestRenderRepresentativeVerificationDeclinedEmail(t *testing.T) {
	body, err := RenderRepresentativeVerificationDeclinedEmail(RepresentativeVerificationEmailData{
		FirstName:    "Ada",
		DisplayName:  "Ada Kitchen",
		DashboardURL: "https://example.com/business/8e376930",
		Reason:       "The document photo was unclear.",
	})
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	for _, want := range []string{
		"Ada",
		"Ada Kitchen",
		"The document photo was unclear.",
		"Try verification again",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("declined email missing %q", want)
		}
	}
}

func TestRenderRepresentativeVerificationResubmittedEmail(t *testing.T) {
	body, err := RenderRepresentativeVerificationResubmittedEmail(RepresentativeVerificationEmailData{
		FirstName:    "Ada",
		DisplayName:  "Ada Kitchen",
		DashboardURL: "https://example.com/business/8e376930",
		Reason:       "Please retake the selfie.",
	})
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	for _, want := range []string{
		"Ada",
		"Ada Kitchen",
		"Please retake the selfie.",
		"Resume verification",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("resubmitted email missing %q", want)
		}
	}
}

func TestRenderCreatorApplicationReceivedEmail(t *testing.T) {
	body, err := RenderCreatorApplicationReceivedEmail(
		CreatorApplicationReceivedEmailData{
			DisplayName: "JohnTech",
			ReferenceID: "8e376930-aa0b-4a43-b82d-0fac1e2c28ed",
		},
	)
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	for _, want := range []string{
		"JohnTech",
		"24 hours",
		"48 hours",
		"creator profile",
		"8e376930-aa0b-4a43-b82d-0fac1e2c28ed",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("creator application email missing %q", want)
		}
	}
}

func TestRenderBusinessVerificationApprovedEmail(t *testing.T) {
	body, err := RenderBusinessVerificationApprovedEmail(BusinessVerificationEmailData{
		FirstName:    "Ada",
		DisplayName:  "Ada Kitchen Ltd",
		DashboardURL: "https://example.com/business/8e376930",
	})
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	for _, want := range []string{
		"Ada",
		"Ada Kitchen Ltd",
		"Tier 3",
		"Business verification complete",
		"https://example.com/business/8e376930",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("business approved email missing %q", want)
		}
	}
}

func TestRenderBusinessVerificationDeclinedEmail(t *testing.T) {
	body, err := RenderBusinessVerificationDeclinedEmail(BusinessVerificationEmailData{
		FirstName:    "Ada",
		DisplayName:  "Ada Kitchen Ltd",
		DashboardURL: "https://example.com/business/8e376930",
		Reason:       "Company not found in registry.",
	})
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	for _, want := range []string{
		"Ada",
		"Ada Kitchen Ltd",
		"Company not found in registry.",
		"Try business verification again",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("business declined email missing %q", want)
		}
	}
}

func TestRenderBusinessVerificationResubmittedEmail(t *testing.T) {
	body, err := RenderBusinessVerificationResubmittedEmail(BusinessVerificationEmailData{
		FirstName:    "Ada",
		DisplayName:  "Ada Kitchen Ltd",
		DashboardURL: "https://example.com/business/8e376930",
		Reason:       "Please confirm the registration number.",
	})
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	for _, want := range []string{
		"Ada",
		"Ada Kitchen Ltd",
		"Please confirm the registration number.",
		"Resume business verification",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("business resubmitted email missing %q", want)
		}
	}
}

func TestRenderCreatorApplicationApprovedEmail(t *testing.T) {
	body, err := RenderCreatorApplicationApprovedEmail(CreatorApplicationDecisionEmailData{
		FirstName:    "Ada",
		DisplayName:  "Ada Creates",
		DashboardURL: "https://example.com/creator",
		ReferenceID:  "ref-1",
	})
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	for _, want := range []string{"Ada", "Ada Creates", "approved", "active", "https://example.com/creator"} {
		if !strings.Contains(body, want) {
			t.Fatalf("approved email missing %q", want)
		}
	}
}

func TestRenderCreatorApplicationRejectedEmail(t *testing.T) {
	body, err := RenderCreatorApplicationRejectedEmail(CreatorApplicationDecisionEmailData{
		FirstName:   "Ada",
		DisplayName: "Ada Creates",
		Reason:      "Engagement signals could not be verified",
		ReferenceID: "ref-1",
	})
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	for _, want := range []string{"Ada", "Ada Creates", "unable to approve", "Engagement signals could not be verified", "ref-1"} {
		if !strings.Contains(body, want) {
			t.Fatalf("rejected email missing %q", want)
		}
	}
}
