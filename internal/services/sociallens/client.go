// Package sociallens is a minimal server-side client for the SocialLens
// public social media data API (https://sociallens.dev). The API key never
// leaves the server. Only the endpoints needed by the creator review pipeline
// are wrapped: public profile metrics and a profile's recent posts.
package sociallens

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultBaseURL is the SocialLens API base URL.
	DefaultBaseURL = "https://api.sociallens.dev"
	defaultTimeout = 15 * time.Second
	maxBodyBytes   = 4 << 20
)

var (
	// ErrNotConfigured means SOCIALENS_API_KEY is missing.
	ErrNotConfigured = errors.New("sociallens: api key is not configured")
	// ErrInvalidKey means the key was missing, wrong or revoked (401).
	ErrInvalidKey = errors.New("sociallens: api key was rejected")
	// ErrFreeTierExhausted means there are no free reads or paid credits left (402).
	ErrFreeTierExhausted = errors.New("sociallens: no credits remaining")
	// ErrEmailNotVerified means the provider account email is unverified (403).
	ErrEmailNotVerified = errors.New("sociallens: provider account email is not verified")
	// ErrRateLimited means more than 60 requests per minute were made (429).
	ErrRateLimited = errors.New("sociallens: rate limit exceeded")
	// ErrAccountBusy means the provider asked us to retry shortly (409).
	ErrAccountBusy = errors.New("sociallens: provider account busy")
	// ErrPlatformNotAvailable means the endpoint does not support the platform (501).
	ErrPlatformNotAvailable = errors.New("sociallens: platform not supported for this endpoint")
	// ErrBadRequest means parameters were rejected (400).
	ErrBadRequest = errors.New("sociallens: bad request")
	// ErrInvalidResponse means the provider answered with an unreadable body.
	ErrInvalidResponse = errors.New("sociallens: invalid response")
)

// APIError carries a non-2xx response from SocialLens.
type APIError struct {
	StatusCode int
	Code       string
	Message    string
	RetryAfter time.Duration
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("sociallens: request failed with status %d: %s", e.StatusCode, e.Message)
	}
	return fmt.Sprintf("sociallens: request failed with status %d", e.StatusCode)
}

// Unwrap maps the HTTP status to a sentinel error when there is one.
func (e *APIError) Unwrap() error {
	switch e.StatusCode {
	case http.StatusBadRequest:
		return ErrBadRequest
	case http.StatusUnauthorized:
		return ErrInvalidKey
	case http.StatusPaymentRequired:
		return ErrFreeTierExhausted
	case http.StatusForbidden:
		return ErrEmailNotVerified
	case http.StatusConflict:
		return ErrAccountBusy
	case http.StatusTooManyRequests:
		return ErrRateLimited
	case http.StatusNotImplemented:
		return ErrPlatformNotAvailable
	case http.StatusServiceUnavailable:
		return ErrSourceUnavailable
	default:
		return nil
	}
}

// ErrSourceUnavailable means the platform did not respond or blocked the read (503).
var ErrSourceUnavailable = errors.New("sociallens: source unavailable")

// IsTransient reports whether a retry may succeed. Only network errors and
// provider-side failures (429, 409, 5xx, timeouts) are transient; request,
// key, credits and invalid-response errors are not.
func IsTransient(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrInvalidResponse) ||
		errors.Is(err, ErrNotConfigured) ||
		errors.Is(err, ErrInvalidKey) ||
		errors.Is(err, ErrFreeTierExhausted) ||
		errors.Is(err, ErrEmailNotVerified) ||
		errors.Is(err, ErrBadRequest) ||
		errors.Is(err, ErrPlatformNotAvailable) {
		return false
	}
	if errors.Is(err, ErrRateLimited) ||
		errors.Is(err, ErrSourceUnavailable) ||
		errors.Is(err, ErrAccountBusy) ||
		errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	if errors.Is(err, context.Canceled) {
		return false
	}

	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode >= 500
	}

	// Remaining errors are transport-level (DNS, connection reset, timeout).
	return true
}

// Profile is the normalized public profile returned by GET /v1/profile.
type Profile struct {
	Username         string  `json:"username"`
	Platform         string  `json:"platform"`
	Nickname         *string `json:"nickname"`
	Verified         bool    `json:"verified"`
	Private          bool    `json:"private"`
	Exists           *bool   `json:"exists"`
	Followers        *int64  `json:"followers"`
	FollowersRounded *int64  `json:"followers_rounded"`
	IsExact          *bool   `json:"is_exact"`
	Following        *int64  `json:"following"`
	Likes            *int64  `json:"likes"`
	Videos           *int64  `json:"videos"`
	Bio              *string `json:"bio"`
	Avatar           *string `json:"avatar"`
	ID               *string `json:"id"`
	CreatedAt        *string `json:"created_at"`
	FetchedAt        *string `json:"fetched_at"`
}

// Missing reports whether the provider returned a definitive "profile does
// not exist" answer. The field is optional on some endpoints, so an absent
// value is treated as existing.
func (p *Profile) Missing() bool {
	return p == nil || (p.Exists != nil && !*p.Exists)
}

// Post is one public post or video returned by GET /v1/profile-posts.
type Post struct {
	ID          string  `json:"id"`
	URL         string  `json:"url"`
	Caption     *string `json:"caption"`
	PublishedAt *string `json:"published_at"`
	Likes       *int64  `json:"likes"`
	Views       *int64  `json:"views"`
	Comments    *int64  `json:"comments"`
	Shares      *int64  `json:"shares"`
	LikesHidden bool    `json:"likes_hidden"`
}

// ProfilePosts is the normalized response of GET /v1/profile-posts.
type ProfilePosts struct {
	Exists    *bool   `json:"exists"`
	Username  string  `json:"username"`
	Platform  string  `json:"platform"`
	Private   *bool   `json:"private"`
	Count     int     `json:"count"`
	HasMore   bool    `json:"has_more"`
	Posts     []Post  `json:"posts"`
	FetchedAt *string `json:"fetched_at"`
}

// Missing reports whether the provider returned a definitive "profile does
// not exist / has no public posts" answer.
func (p *ProfilePosts) Missing() bool {
	return p == nil || (p.Exists != nil && !*p.Exists)
}

// Client is a server-side SocialLens API client.
type Client struct {
	apiKey     string
	baseURL    string
	httpClient *http.Client
}

// Option customizes a Client.
type Option func(*Client)

// WithHTTPClient replaces the HTTP client (used by tests).
func WithHTTPClient(client *http.Client) Option {
	return func(c *Client) {
		if client != nil {
			c.httpClient = client
		}
	}
}

// NewClient creates a SocialLens client. dnsServer is optional; when set
// (for example "8.8.8.8:53") the client resolves the API host through that
// server instead of the system resolver. Leave it empty in production.
func NewClient(apiKey, baseURL, dnsServer string, opts ...Option) *Client {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultBaseURL
	}

	client := &Client{
		apiKey:     strings.TrimSpace(apiKey),
		baseURL:    strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		httpClient: newHTTPClient(strings.TrimSpace(dnsServer)),
	}

	for _, opt := range opts {
		opt(client)
	}

	return client
}

func newHTTPClient(dnsServer string) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConns = 10
	transport.MaxIdleConnsPerHost = 4

	if dnsServer != "" {
		resolver := &net.Resolver{
			PreferGo: true,
			Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
				dialer := &net.Dialer{Timeout: 5 * time.Second}
				return dialer.DialContext(ctx, network, dnsServer)
			},
		}
		dialer := &net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
			Resolver:  resolver,
		}
		transport.DialContext = dialer.DialContext
	}

	return &http.Client{
		Timeout:   defaultTimeout,
		Transport: transport,
	}
}

// Profile fetches public profile metrics for one handle.
func (c *Client) Profile(
	ctx context.Context,
	platform string,
	username string,
) (*Profile, error) {
	query := url.Values{}
	query.Set("username", cleanUsername(username))
	query.Set("platform", strings.ToLower(strings.TrimSpace(platform)))

	var profile Profile
	if err := c.get(ctx, "/v1/profile", query, &profile); err != nil {
		return nil, err
	}

	return &profile, nil
}

// ProfilePosts fetches the most recent public posts of one profile.
// limit is clamped to 1..50.
func (c *Client) ProfilePosts(
	ctx context.Context,
	platform string,
	username string,
	limit int,
) (*ProfilePosts, error) {
	if limit < 1 {
		limit = 1
	}
	if limit > 50 {
		limit = 50
	}

	query := url.Values{}
	query.Set("username", cleanUsername(username))
	query.Set("platform", strings.ToLower(strings.TrimSpace(platform)))
	query.Set("limit", strconv.Itoa(limit))

	var posts ProfilePosts
	if err := c.get(ctx, "/v1/profile-posts", query, &posts); err != nil {
		return nil, err
	}

	return &posts, nil
}

func (c *Client) get(
	ctx context.Context,
	path string,
	query url.Values,
	out any,
) error {
	if c.apiKey == "" {
		return ErrNotConfigured
	}

	endpoint := c.baseURL + path + "?" + query.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("sociallens: build request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("sociallens: request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil {
		return fmt.Errorf("sociallens: read response: %w", err)
	}
	if len(body) > maxBodyBytes {
		return ErrInvalidResponse
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return parseAPIError(resp, body)
	}

	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidResponse, err)
	}

	return nil
}

func parseAPIError(resp *http.Response, body []byte) error {
	var envelope struct {
		Error      string `json:"error"`
		Message    string `json:"message"`
		RetryAfter *int   `json:"retry_after"`
	}
	_ = json.Unmarshal(body, &envelope)

	apiErr := &APIError{
		StatusCode: resp.StatusCode,
		Code:       envelope.Error,
		Message:    envelope.Message,
	}

	if envelope.RetryAfter != nil && *envelope.RetryAfter > 0 {
		apiErr.RetryAfter = time.Duration(*envelope.RetryAfter) * time.Second
	} else if raw := strings.TrimSpace(resp.Header.Get("Retry-After")); raw != "" {
		if seconds, err := strconv.Atoi(raw); err == nil && seconds > 0 {
			apiErr.RetryAfter = time.Duration(seconds) * time.Second
		}
	}

	return apiErr
}

func cleanUsername(username string) string {
	username = strings.TrimSpace(username)
	username = strings.TrimPrefix(username, "@")
	return username
}
