package sociallens

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProfileSuccess(t *testing.T) {
	var gotPath, gotAuth, gotUsername, gotPlatform string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotUsername = r.URL.Query().Get("username")
		gotPlatform = r.URL.Query().Get("platform")

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"username": "upeh_the3rd",
			"platform": "tiktok",
			"verified": true,
			"private": false,
			"followers": 12345,
			"is_exact": true,
			"videos": 42,
			"fetched_at": "2026-12-07T04:26:00Z"
		}`))
	}))
	defer server.Close()

	client := NewClient("sk_test_key", server.URL, "", WithHTTPClient(server.Client()))

	profile, err := client.Profile(context.Background(), "TikTok", "@upeh_the3rd")
	if err != nil {
		t.Fatalf("profile: %v", err)
	}

	if gotPath != "/v1/profile" {
		t.Fatalf("path = %q", gotPath)
	}
	if gotAuth != "Bearer sk_test_key" {
		t.Fatalf("authorization = %q", gotAuth)
	}
	if gotUsername != "upeh_the3rd" || gotPlatform != "tiktok" {
		t.Fatalf("query username=%q platform=%q", gotUsername, gotPlatform)
	}
	if profile.Followers == nil || *profile.Followers != 12345 {
		t.Fatalf("unexpected followers: %v", profile.Followers)
	}
	if profile.Missing() {
		t.Fatal("existing profile reported as missing")
	}
	if profile.Private || !profile.Verified {
		t.Fatalf("unexpected flags: %+v", profile)
	}
}

func TestProfilePostsParsesNullableCounters(t *testing.T) {
	var gotLimit string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/profile-posts" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		gotLimit = r.URL.Query().Get("limit")

		_, _ = w.Write([]byte(`{
			"exists": true,
			"username": "natgeo",
			"platform": "instagram",
			"count": 2,
			"posts": [
				{"id": "1", "url": "https://www.instagram.com/p/1/", "published_at": "2026-10-27T18:00:03.000Z", "likes": 45580, "views": 1718122, "comments": 261, "shares": null, "likes_hidden": false},
				{"id": "2", "url": "https://www.instagram.com/p/2/", "published_at": "2026-10-20T16:06:30.000Z", "likes": null, "views": null, "comments": 273, "shares": null, "likes_hidden": true}
			]
		}`))
	}))
	defer server.Close()

	client := NewClient("key", server.URL, "", WithHTTPClient(server.Client()))

	posts, err := client.ProfilePosts(context.Background(), "instagram", "natgeo", 3)
	if err != nil {
		t.Fatalf("profile posts: %v", err)
	}

	if gotLimit != "3" {
		t.Fatalf("limit = %q, want 3", gotLimit)
	}
	if posts.Missing() || len(posts.Posts) != 2 {
		t.Fatalf("unexpected posts response: %+v", posts)
	}
	if posts.Posts[0].Views == nil || *posts.Posts[0].Views != 1718122 {
		t.Fatalf("first post views = %v", posts.Posts[0].Views)
	}
	if posts.Posts[1].Views != nil || posts.Posts[1].Likes != nil || !posts.Posts[1].LikesHidden {
		t.Fatalf("second post should have hidden counters: %+v", posts.Posts[1])
	}
}

func TestProfilePostsClampsLimit(t *testing.T) {
	var gotLimit string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotLimit = r.URL.Query().Get("limit")
		_, _ = w.Write([]byte(`{"exists": true, "posts": []}`))
	}))
	defer server.Close()

	client := NewClient("key", server.URL, "", WithHTTPClient(server.Client()))

	if _, err := client.ProfilePosts(context.Background(), "tiktok", "x", 1000); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotLimit != "50" {
		t.Fatalf("limit = %q, want 50", gotLimit)
	}
}

func TestMissingProfileIsDataNotError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"exists": false}`))
	}))
	defer server.Close()

	client := NewClient("key", server.URL, "", WithHTTPClient(server.Client()))

	profile, err := client.Profile(context.Background(), "tiktok", "nobody")
	if err != nil {
		t.Fatalf("missing profile returned error: %v", err)
	}
	if !profile.Missing() {
		t.Fatal("expected Missing() to be true")
	}
}

func TestErrorMapping(t *testing.T) {
	cases := []struct {
		name      string
		status    int
		body      string
		wantErr   error
		transient bool
	}{
		{"bad request", 400, `{"error":"bad_request","message":"bad"}`, ErrBadRequest, false},
		{"invalid key", 401, `{"error":"invalid_token","message":"nope"}`, ErrInvalidKey, false},
		{"no credits", 402, `{"error":"free_tier_exhausted","message":"buy"}`, ErrFreeTierExhausted, false},
		{"email unverified", 403, `{"error":"email_not_verified","message":"verify"}`, ErrEmailNotVerified, false},
		{"busy", 409, `{"error":"account_busy","message":"retry"}`, ErrAccountBusy, true},
		{"rate limited", 429, `{"error":"rate_limited","message":"slow","retry_after":12}`, ErrRateLimited, true},
		{"platform unavailable", 501, `{"error":"platform_not_available","message":"no"}`, ErrPlatformNotAvailable, false},
		{"source down", 503, `{"error":"source_unavailable","message":"down"}`, ErrSourceUnavailable, true},
		{"other server error", 500, `{"error":"boom","message":"x"}`, nil, true},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if testCase.status == http.StatusTooManyRequests {
					w.Header().Set("Retry-After", "12")
				}
				w.WriteHeader(testCase.status)
				_, _ = w.Write([]byte(testCase.body))
			}))
			defer server.Close()

			client := NewClient("key", server.URL, "", WithHTTPClient(server.Client()))
			_, err := client.Profile(context.Background(), "tiktok", "handle")
			if err == nil {
				t.Fatal("expected error")
			}
			if testCase.wantErr != nil && !errors.Is(err, testCase.wantErr) {
				t.Fatalf("error %v does not match %v", err, testCase.wantErr)
			}
			if got := IsTransient(err); got != testCase.transient {
				t.Fatalf("IsTransient = %v, want %v", got, testCase.transient)
			}

			if testCase.status == http.StatusTooManyRequests {
				var apiErr *APIError
				if !errors.As(err, &apiErr) || apiErr.RetryAfter.Seconds() != 12 {
					t.Fatalf("expected retry-after 12s, got %#v", err)
				}
			}
		})
	}
}

func TestNotConfiguredMakesNoRequest(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	client := NewClient("", server.URL, "", WithHTTPClient(server.Client()))

	_, err := client.Profile(context.Background(), "tiktok", "handle")
	if !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("expected ErrNotConfigured, got %v", err)
	}
	if called {
		t.Fatal("provider was called without a key")
	}
	if IsTransient(err) {
		t.Fatal("not configured must not be transient")
	}
}

func TestInvalidJSONIsNotTransient(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`not json`))
	}))
	defer server.Close()

	client := NewClient("key", server.URL, "", WithHTTPClient(server.Client()))

	_, err := client.Profile(context.Background(), "tiktok", "handle")
	if !errors.Is(err, ErrInvalidResponse) {
		t.Fatalf("expected ErrInvalidResponse, got %v", err)
	}
	if IsTransient(err) {
		t.Fatal("invalid response must not be transient")
	}
}
