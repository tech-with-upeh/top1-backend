// Package didit is a minimal server-side client for the Didit verification
// REST API (https://verification.didit.me/v3). The API key never leaves the
// server; browsers only ever receive the hosted session URL.
package didit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const defaultTimeout = 15 * time.Second

var (
	// ErrNotConfigured means DIDIT_API_KEY is missing.
	ErrNotConfigured = errors.New("didit: api key is not configured")
	// ErrUnauthorized means the key was rejected (missing, incorrect or revoked).
	ErrUnauthorized = errors.New("didit: api key was rejected")
	// ErrNotFound means the session does not exist for this application.
	ErrNotFound = errors.New("didit: session not found")
)

// APIError carries a non-2xx response from Didit.
type APIError struct {
	StatusCode int
	Detail     string
}

func (e *APIError) Error() string {
	if e.Detail == "" {
		return fmt.Sprintf("didit: request failed with status %d", e.StatusCode)
	}
	return fmt.Sprintf("didit: request failed with status %d: %s", e.StatusCode, e.Detail)
}

type CreateSessionInput struct {
	WorkflowID string         `json:"workflow_id"`
	VendorData string         `json:"vendor_data,omitempty"`
	Callback   string         `json:"callback,omitempty"`
	Metadata   map[string]any `json:"metadata,omitempty"`
}

type Session struct {
	SessionID    string `json:"session_id"`
	SessionToken string `json:"session_token"`
	URL          string `json:"url"`
	Status       string `json:"status"`
	WorkflowID   string `json:"workflow_id"`
	VendorData   string `json:"vendor_data"`
}

type IDVerification struct {
	FirstName      string   `json:"first_name"`
	LastName       string   `json:"last_name"`
	FullName       string   `json:"full_name"`
	DocumentType   string   `json:"document_type"`
	DocumentNumber string   `json:"document_number"`
	DateOfBirth    string   `json:"date_of_birth"`
	Nationality    string   `json:"nationality"`
	ExpirationDate string   `json:"expiration_date"`
	IssuingState   string   `json:"issuing_state"`
	Address        string   `json:"address"`
	Warnings       []string `json:"warnings"`
}

type LivenessCheck struct {
	Status   string   `json:"status"`
	Score    *float64 `json:"score"`
	Method   string   `json:"method"`
	Warnings []string `json:"warnings"`
}

type FaceMatch struct {
	Status   string   `json:"status"`
	Score    *float64 `json:"score"`
	Warnings []string `json:"warnings"`
}

type AMLScreening struct {
	Status    string `json:"status"`
	TotalHits int    `json:"total_hits"`
}

type Review struct {
	User      string `json:"user"`
	NewStatus string `json:"new_status"`
	Comment   string `json:"comment"`
	CreatedAt string `json:"created_at"`
}

type RegistryCompany struct {
	CompanyName        string `json:"company_name"`
	RegistrationNumber string `json:"registration_number"`
	CountryCode        string `json:"country_code"`
	CompanyType        string `json:"company_type"`
	RegistryStatus     string `json:"registry_status"`
	IncorporationDate  string `json:"incorporation_date"`
	RegisteredAddress  string `json:"registered_address"`
	IsFromRegistry     bool   `json:"is_from_registry"`
	VerificationStatus string `json:"verification_status"`
	FetchStatus        string `json:"fetch_status"`
}

type RegistryCheck struct {
	Status       string            `json:"status"`
	NodeID       string            `json:"node_id"`
	DataResolved bool              `json:"data_resolved"`
	Company      *RegistryCompany  `json:"company"`
	Warnings     []json.RawMessage `json:"warnings"`
}

// Decision holds the V3 plural arrays. Legacy singular keys are intentionally
// not read: they only ship to destinations pinned to v1/v2 webhook versions.
type Decision struct {
	IDVerifications []IDVerification `json:"id_verifications"`
	LivenessChecks  []LivenessCheck  `json:"liveness_checks"`
	FaceMatches     []FaceMatch      `json:"face_matches"`
	AMLScreenings   []AMLScreening   `json:"aml_screenings"`
	RegistryChecks  []RegistryCheck  `json:"registry_checks"`
	Reviews         []Review         `json:"reviews"`
}

type DecisionResponse struct {
	SessionID   string         `json:"session_id"`
	SessionKind string         `json:"session_kind"`
	WorkflowID  string         `json:"workflow_id"`
	Status      string         `json:"status"`
	VendorData  string         `json:"vendor_data"`
	Metadata    map[string]any `json:"metadata"`
	// Webhook payloads nest the checks under "decision"; GET
	// /v3/session/{id}/decision/ returns them at the top level.
	Decision *Decision `json:"decision"`

	IDVerifications []IDVerification `json:"id_verifications"`
	LivenessChecks  []LivenessCheck  `json:"liveness_checks"`
	FaceMatches     []FaceMatch      `json:"face_matches"`
	AMLScreenings   []AMLScreening   `json:"aml_screenings"`
	RegistryChecks  []RegistryCheck  `json:"registry_checks"`
	Reviews         []Review         `json:"reviews"`
}

// Checks returns the decision regardless of which envelope the response used.
func (d *DecisionResponse) Checks() *Decision {
	if d.Decision != nil {
		return d.Decision
	}

	if d.IDVerifications == nil && d.LivenessChecks == nil &&
		d.FaceMatches == nil && d.AMLScreenings == nil &&
		d.RegistryChecks == nil && d.Reviews == nil {
		return nil
	}

	return &Decision{
		IDVerifications: d.IDVerifications,
		LivenessChecks:  d.LivenessChecks,
		FaceMatches:     d.FaceMatches,
		AMLScreenings:   d.AMLScreenings,
		RegistryChecks:  d.RegistryChecks,
		Reviews:         d.Reviews,
	}
}

type Client struct {
	apiKey  string
	baseURL string
	http    *http.Client
}

func NewClient(apiKey, baseURL string) *Client {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "https://verification.didit.me"
	}

	return &Client{
		apiKey:  strings.TrimSpace(apiKey),
		baseURL: strings.TrimRight(baseURL, "/"),
		http:    &http.Client{Timeout: defaultTimeout},
	}
}

func (c *Client) Configured() bool {
	return c != nil && c.apiKey != ""
}

func (c *Client) CreateSession(
	ctx context.Context,
	input CreateSessionInput,
) (*Session, error) {
	if !c.Configured() {
		return nil, ErrNotConfigured
	}

	body, err := json.Marshal(input)
	if err != nil {
		return nil, fmt.Errorf("didit: encode create session: %w", err)
	}

	var session Session
	if err := c.do(ctx, http.MethodPost, "/v3/session/", body, &session); err != nil {
		return nil, err
	}

	return &session, nil
}

func (c *Client) GetDecision(
	ctx context.Context,
	sessionID string,
) (*DecisionResponse, error) {
	if !c.Configured() {
		return nil, ErrNotConfigured
	}

	var decision DecisionResponse
	path := "/v3/session/" + sessionID + "/decision/"
	if err := c.do(ctx, http.MethodGet, path, nil, &decision); err != nil {
		return nil, err
	}

	return &decision, nil
}

// UpdateStatus forces a session status. Used for sandbox verification and by
// operations when a delivery needs to be replayed.
func (c *Client) UpdateStatus(
	ctx context.Context,
	sessionID string,
	status string,
) error {
	if !c.Configured() {
		return ErrNotConfigured
	}

	body, err := json.Marshal(map[string]string{
		"new_status": status,
		"comment":    "Status updated by Top1",
	})
	if err != nil {
		return fmt.Errorf("didit: encode update status: %w", err)
	}

	path := "/v3/session/" + sessionID + "/update-status/"
	return c.do(ctx, http.MethodPatch, path, body, nil)
}

func (c *Client) do(
	ctx context.Context,
	method string,
	path string,
	body []byte,
	out any,
) error {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return fmt.Errorf("didit: build request: %w", err)
	}

	req.Header.Set("x-api-key", c.apiKey)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("didit: request: %w", err)
	}
	defer res.Body.Close()

	payload, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("didit: read response: %w", err)
	}

	if res.StatusCode < 200 || res.StatusCode >= 300 {
		detail := strings.TrimSpace(string(payload))

		var envelope struct {
			Detail string `json:"detail"`
			Code   string `json:"code"`
		}
		if json.Unmarshal(payload, &envelope) == nil && envelope.Detail != "" {
			detail = envelope.Detail
		}

		switch res.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return fmt.Errorf("%w: %s", ErrUnauthorized, detail)
		case http.StatusNotFound:
			return fmt.Errorf("%w: %s", ErrNotFound, detail)
		}

		return &APIError{StatusCode: res.StatusCode, Detail: detail}
	}

	if out == nil || len(payload) == 0 {
		return nil
	}

	if err := json.Unmarshal(payload, out); err != nil {
		return fmt.Errorf("didit: decode response: %w", err)
	}

	return nil
}
