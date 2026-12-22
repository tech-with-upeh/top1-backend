// Package flutterwave is the server-side foundation for Flutterwave API
// integration. Test vs live mode is determined by the API key prefix, not by
// a different host. Only webhook authentication and client configuration live
// here in Phase 0/1; collection and payout endpoints are added in later phases.
package flutterwave

import (
	"crypto/subtle"
	"net/http"
	"strings"
	"time"
)

const (
	// DefaultBaseURL is Flutterwave's v3 API base.
	DefaultBaseURL = "https://api.flutterwave.com/v3"
	defaultTimeout = 20 * time.Second
)

// Client holds server-side Flutterwave credentials. Secret fields are never
// returned to clients or logged.
type Client struct {
	secretKey     string
	publicKey     string
	encryptionKey string
	webhookHash   string
	baseURL       string
	httpClient    *http.Client
}

// Option customizes a Client.
type Option func(*Client)

// WithHTTPClient replaces the underlying HTTP client (used by tests).
func WithHTTPClient(client *http.Client) Option {
	return func(c *Client) {
		if client != nil {
			c.httpClient = client
		}
	}
}

// NewClient creates a Flutterwave client. Empty credentials are allowed so
// the API can boot before provider access is provisioned; Enabled reports
// whether calls can be authenticated.
func NewClient(
	secretKey string,
	publicKey string,
	encryptionKey string,
	webhookHash string,
	baseURL string,
	opts ...Option,
) *Client {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultBaseURL
	}

	client := &Client{
		secretKey:     strings.TrimSpace(secretKey),
		publicKey:     strings.TrimSpace(publicKey),
		encryptionKey: strings.TrimSpace(encryptionKey),
		webhookHash:   strings.TrimSpace(webhookHash),
		baseURL:       strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		httpClient:    &http.Client{Timeout: defaultTimeout},
	}

	for _, opt := range opts {
		opt(client)
	}

	return client
}

// Enabled reports whether the secret key needed for server-side API calls is
// configured.
func (c *Client) Enabled() bool {
	return c != nil && c.secretKey != ""
}

// WebhookConfigured reports whether a shared verif-hash secret is configured.
func (c *Client) WebhookConfigured() bool {
	return c != nil && c.webhookHash != ""
}

// VerifyWebhookHash compares the incoming verif-hash header against the
// configured shared secret in constant time.
func (c *Client) VerifyWebhookHash(headerValue string) bool {
	if !c.WebhookConfigured() {
		return false
	}
	provided := strings.TrimSpace(headerValue)
	if provided == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(c.webhookHash), []byte(provided)) == 1
}
