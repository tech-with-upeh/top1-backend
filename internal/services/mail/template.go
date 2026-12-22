package mail

import (
	"bytes"
	"embed"
	"html/template"
)

//go:embed templates/*.html
var emailTemplates embed.FS

type VerificationEmailData struct {
	FirstName       string
	OTP             string
	VerificationURL string
}

type PasswordResetEmailData struct {
	FirstName string
	ResetURL  string
}

type WelcomeEmailData struct {
	FirstName   string
	IdentityURL string
	CreatorURL  string
	BusinessURL string
}

type CreatorApplicationReceivedEmailData struct {
	DisplayName string
	ReferenceID string
}

type BusinessApplicationReceivedEmailData struct {
	FirstName   string
	DisplayName string
	ReferenceID string
	ProfileURL  string
}

// RepresentativeVerificationEmailData covers the tier-2 emails: approved, declined and
// resubmitted. Reason is empty for approvals.
type RepresentativeVerificationEmailData struct {
	FirstName    string
	DisplayName  string
	DashboardURL string
	Reason       string
}

func RenderVerificationEmail(data VerificationEmailData) (string, error) {
	tmpl, err := template.ParseFS(
		emailTemplates,
		"templates/verification.html",
	)
	if err != nil {
		return "", err
	}

	var body bytes.Buffer

	if err := tmpl.Execute(&body, data); err != nil {
		return "", err
	}

	return body.String(), nil
}

func RenderPasswordResetEmail(data PasswordResetEmailData) (string, error) {
	tmpl, err := template.ParseFS(
		emailTemplates,
		"templates/password_reset.html",
	)
	if err != nil {
		return "", err
	}

	var body bytes.Buffer

	if err := tmpl.Execute(&body, data); err != nil {
		return "", err
	}

	return body.String(), nil
}

func RenderWelcomeEmail(data WelcomeEmailData) (string, error) {
	tmpl, err := template.ParseFS(
		emailTemplates,
		"templates/welcome.html",
	)
	if err != nil {
		return "", err
	}

	var body bytes.Buffer

	if err := tmpl.Execute(&body, data); err != nil {
		return "", err
	}

	return body.String(), nil
}

func RenderCreatorApplicationReceivedEmail(
	data CreatorApplicationReceivedEmailData,
) (string, error) {
	tmpl, err := template.ParseFS(
		emailTemplates,
		"templates/creator_application_received.html",
	)
	if err != nil {
		return "", err
	}

	var body bytes.Buffer

	if err := tmpl.Execute(&body, data); err != nil {
		return "", err
	}

	return body.String(), nil
}

func RenderBusinessApplicationReceivedEmail(
	data BusinessApplicationReceivedEmailData,
) (string, error) {
	tmpl, err := template.ParseFS(
		emailTemplates,
		"templates/business_application_received.html",
	)
	if err != nil {
		return "", err
	}

	var body bytes.Buffer

	if err := tmpl.Execute(&body, data); err != nil {
		return "", err
	}

	return body.String(), nil
}

// BusinessVerificationEmailData covers the tier-3 emails: approved, declined
// and resubmitted. Reason is empty for approvals.
type BusinessVerificationEmailData struct {
	FirstName    string
	DisplayName  string
	DashboardURL string
	Reason       string
}

func RenderBusinessVerificationApprovedEmail(
	data BusinessVerificationEmailData,
) (string, error) {
	return renderBusinessVerificationTemplate(
		"templates/business_verification_approved.html",
		data,
	)
}

func RenderBusinessVerificationDeclinedEmail(
	data BusinessVerificationEmailData,
) (string, error) {
	return renderBusinessVerificationTemplate(
		"templates/business_verification_declined.html",
		data,
	)
}

func RenderBusinessVerificationResubmittedEmail(
	data BusinessVerificationEmailData,
) (string, error) {
	return renderBusinessVerificationTemplate(
		"templates/business_verification_resubmitted.html",
		data,
	)
}

func renderBusinessVerificationTemplate(
	name string,
	data BusinessVerificationEmailData,
) (string, error) {
	tmpl, err := template.ParseFS(emailTemplates, name)
	if err != nil {
		return "", err
	}

	var body bytes.Buffer

	if err := tmpl.Execute(&body, data); err != nil {
		return "", err
	}

	return body.String(), nil
}

func RenderRepresentativeVerificationApprovedEmail(
	data RepresentativeVerificationEmailData,
) (string, error) {
	return renderRepresentativeVerificationTemplate(
		"templates/representative_verification_approved.html",
		data,
	)
}

func RenderRepresentativeVerificationDeclinedEmail(
	data RepresentativeVerificationEmailData,
) (string, error) {
	return renderRepresentativeVerificationTemplate(
		"templates/representative_verification_declined.html",
		data,
	)
}

func RenderRepresentativeVerificationResubmittedEmail(
	data RepresentativeVerificationEmailData,
) (string, error) {
	return renderRepresentativeVerificationTemplate(
		"templates/representative_verification_resubmitted.html",
		data,
	)
}

func renderRepresentativeVerificationTemplate(
	name string,
	data RepresentativeVerificationEmailData,
) (string, error) {
	tmpl, err := template.ParseFS(emailTemplates, name)
	if err != nil {
		return "", err
	}

	var body bytes.Buffer

	if err := tmpl.Execute(&body, data); err != nil {
		return "", err
	}

	return body.String(), nil
}

// CreatorApplicationDecisionEmailData covers the creator review outcome emails.
// Reason is only shown for rejections.
type CreatorApplicationDecisionEmailData struct {
	FirstName    string
	DisplayName  string
	DashboardURL string
	Reason       string
	ReferenceID  string
}

func RenderCreatorApplicationApprovedEmail(
	data CreatorApplicationDecisionEmailData,
) (string, error) {
	return renderDecisionTemplate(
		"templates/creator_application_approved.html",
		data,
	)
}

func RenderCreatorApplicationRejectedEmail(
	data CreatorApplicationDecisionEmailData,
) (string, error) {
	return renderDecisionTemplate(
		"templates/creator_application_rejected.html",
		data,
	)
}

func renderDecisionTemplate(path string, data CreatorApplicationDecisionEmailData) (string, error) {
	tmpl, err := template.ParseFS(emailTemplates, path)
	if err != nil {
		return "", err
	}

	var body bytes.Buffer
	if err := tmpl.Execute(&body, data); err != nil {
		return "", err
	}

	return body.String(), nil
}
