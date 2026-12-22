package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	"top1/internal/models"
	"top1/internal/services/sociallens"
)

func int64Ptr(value int64) *int64 { return &value }
func floatPtr(value float64) *float64 {
	return &value
}

func TestCreatorTierBoundaries(t *testing.T) {
	cases := []struct {
		followers int64
		want      string
	}{
		{0, models.CreatorTierNano},
		{9_999, models.CreatorTierNano},
		{10_000, models.CreatorTierMicro},
		{99_999, models.CreatorTierMicro},
		{100_000, models.CreatorTierMid},
		{499_999, models.CreatorTierMid},
		{500_000, models.CreatorTierMacro},
		{999_999, models.CreatorTierMacro},
		{1_000_000, models.CreatorTierMega},
		{25_000_000, models.CreatorTierMega},
	}

	for _, testCase := range cases {
		if got := creatorTierFromFollowers(testCase.followers); got != testCase.want {
			t.Fatalf("tier(%d) = %q, want %q", testCase.followers, got, testCase.want)
		}
	}
}

func TestScoreCreatorMetricsBounds(t *testing.T) {
	score, tier, breakdown := scoreCreatorMetrics([]creatorAccountMetric{{
		Followers:      100,
		AverageViews:   int64Ptr(10),
		EngagementRate: floatPtr(0),
	}}, false)

	if score != 0 || tier != models.CreatorTierNano {
		t.Fatalf("floor score = %d tier = %q", score, tier)
	}
	if breakdown.FollowersScore != 0 || breakdown.ViewsScore != 0 || breakdown.EngagementScore != 0 {
		t.Fatalf("unexpected floor breakdown: %+v", breakdown)
	}

	score, tier, breakdown = scoreCreatorMetrics([]creatorAccountMetric{{
		Followers:      10_000_000,
		AverageViews:   int64Ptr(10_000_000),
		EngagementRate: floatPtr(10),
	}, {
		// Tier comes from the largest account, score aggregates all accounts.
		Followers:      1_000_000,
		AverageViews:   nil,
		EngagementRate: nil,
	}}, false)

	if score != 100 || tier != models.CreatorTierMega {
		t.Fatalf("ceiling score = %d tier = %q, want 100 mega", score, tier)
	}
	if breakdown.FollowersScore != 40 || breakdown.ViewsScore != 40 || breakdown.EngagementScore != 20 {
		t.Fatalf("unexpected ceiling breakdown: %+v", breakdown)
	}
	if breakdown.TotalFollowers != 11_000_000 {
		t.Fatalf("total followers = %d", breakdown.TotalFollowers)
	}
}

func TestScoreCreatorMetricsAveragesAcrossAccounts(t *testing.T) {
	score, _, breakdown := scoreCreatorMetrics([]creatorAccountMetric{{
		Followers:      1_000_000,
		AverageViews:   int64Ptr(100_000),
		EngagementRate: floatPtr(4),
	}, {
		Followers:      500_000,
		AverageViews:   int64Ptr(20_000),
		EngagementRate: floatPtr(8),
	}}, true)

	if !breakdown.Partial {
		t.Fatal("partial flag was not preserved")
	}
	if breakdown.TotalFollowers != 1_500_000 {
		t.Fatalf("total followers = %d", breakdown.TotalFollowers)
	}
	if breakdown.AverageViews != 60_000 {
		t.Fatalf("average views = %d", breakdown.AverageViews)
	}
	if breakdown.EngagementRate != 6 {
		t.Fatalf("engagement rate = %v", breakdown.EngagementRate)
	}
	if score != breakdown.Total {
		t.Fatalf("score %d != breakdown total %d", score, breakdown.Total)
	}

	// The math matches the documented log-normalized components.
	wantFollowers := float64(wantLogNormalized(1_500_000, 2, 7) * 40)
	wantViews := float64(wantLogNormalized(60_000, 1, 7) * 40)
	wantEngagement := 6.0 / 10.0 * 20.0
	want := int(wantFollowers + wantViews + wantEngagement)
	if diff := score - want; diff < -1 || diff > 1 {
		t.Fatalf("score = %d, want about %d", score, want)
	}
}

func TestScoreCreatorMetricsEmpty(t *testing.T) {
	score, tier, breakdown := scoreCreatorMetrics(nil, true)
	if score != 0 || tier != "" {
		t.Fatalf("empty input returned score=%d tier=%q", score, tier)
	}
	if !breakdown.Partial {
		t.Fatal("expected partial flag on empty input")
	}
}

func wantLogNormalized(value, floor, ceil float64) float64 {
	if value <= 0 {
		return 0
	}
	result := (math.Log10(value) - floor) / (ceil - floor)
	if result < 0 {
		return 0
	}
	if result > 1 {
		return 1
	}
	return result
}

func TestComputePostMetricsIgnoresNullViews(t *testing.T) {
	posts := []sociallens.Post{
		{
			ID:       "a",
			Views:    int64Ptr(100),
			Likes:    int64Ptr(10),
			Comments: int64Ptr(5),
			Shares:   int64Ptr(0),
		},
		{
			ID:          "b",
			Views:       nil,
			Likes:       int64Ptr(5),
			Comments:    int64Ptr(5),
			LikesHidden: true,
		},
		{
			ID:     "c",
			Views:  int64Ptr(200),
			Likes:  int64Ptr(20),
			Shares: int64Ptr(0),
		},
	}

	avgViews, engagement, measured := computePostMetrics(posts, 1000)
	if measured != 2 {
		t.Fatalf("measured views = %d, want 2", measured)
	}
	if avgViews == nil || *avgViews != 150 {
		t.Fatalf("average views = %v, want 150", avgViews)
	}
	// Post a: 15% ; post b: 10/1000 = 1% ; post c: 10%. Mean = 8.67%.
	if engagement == nil || *engagement != 8.67 {
		t.Fatalf("engagement = %v, want 8.67", engagement)
	}
}

func TestComputePostMetricsNoViews(t *testing.T) {
	avgViews, engagement, measured := computePostMetrics([]sociallens.Post{
		{ID: "photo", Likes: int64Ptr(20), Comments: int64Ptr(5)},
	}, 500)

	if measured != 0 || avgViews != nil {
		t.Fatalf("expected no measured views, got measured=%d avg=%v", measured, avgViews)
	}
	if engagement == nil || *engagement != 5 {
		t.Fatalf("engagement = %v, want 5", engagement)
	}
}

func TestComputePostMetricsClampsEngagement(t *testing.T) {
	avg, engagement, measured := computePostMetrics([]sociallens.Post{
		{ID: "viral", Views: int64Ptr(10), Likes: int64Ptr(10_000)},
	}, 0)

	if measured != 1 || avg == nil || *avg != 10 {
		t.Fatalf("unexpected avg views: measured=%d avg=%v", measured, avg)
	}
	if engagement == nil || *engagement != 100 {
		t.Fatalf("engagement = %v, want clamped 100", engagement)
	}
}

func TestLatestPostsOrdersAndLimits(t *testing.T) {
	posts := []sociallens.Post{
		{ID: "old", PublishedAt: strPtr("2026-10-01T10:00:00Z")},
		{ID: "undated"},
		{ID: "newest", PublishedAt: strPtr("2026-10-03T10:00:00Z")},
		{ID: "middle", PublishedAt: strPtr("2026-10-02T10:00:00Z")},
	}

	got := latestPosts(posts, 3)
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3", len(got))
	}
	if got[0].ID != "newest" || got[1].ID != "middle" || got[2].ID != "old" {
		t.Fatalf("unexpected order: %s, %s, %s", got[0].ID, got[1].ID, got[2].ID)
	}
}

func TestProfileSnapshotFallsBackToRoundedFollowers(t *testing.T) {
	now := time.Now().UTC()
	exact := false
	snapshot := profileSnapshot(&sociallens.Profile{
		Username:         "handle",
		Platform:         "youtube",
		Followers:        nil,
		FollowersRounded: int64Ptr(12_300),
		IsExact:          &exact,
	}, now)

	if snapshot.Followers == nil || *snapshot.Followers != 12_300 {
		t.Fatalf("followers = %v, want rounded 12300", snapshot.Followers)
	}
	if snapshot.FollowersExact == nil || *snapshot.FollowersExact {
		t.Fatalf("followers_exact = %v, want false", snapshot.FollowersExact)
	}
}

func TestClassifyProviderError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want providerErrorClass
	}{
		{"credits", fmt.Errorf("wrapped: %w", sociallens.ErrFreeTierExhausted), providerStopCredits},
		{"invalid key", sociallens.ErrInvalidKey, providerStopAccount},
		{"unconfigured", sociallens.ErrNotConfigured, providerStopAccount},
		{"platform", sociallens.ErrPlatformNotAvailable, providerNonTransient},
		{"rate limited", sociallens.ErrRateLimited, providerTransient},
		{"unavailable", sociallens.ErrSourceUnavailable, providerTransient},
		{"invalid response", sociallens.ErrInvalidResponse, providerNonTransient},
		{"transport", errors.New("boom"), providerTransient},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, _ := classifyProviderError(testCase.err)
			if got != testCase.want {
				t.Fatalf("class = %v, want %v", got, testCase.want)
			}
		})
	}
}

func TestCreatorAccountSignalJSONRoundTrip(t *testing.T) {
	raw := []byte(`{"accounts":{"id":{"social_account_id":"00000000-0000-0000-0000-000000000001","platform":"instagram","handle":"natgeo","status":"ok","measured_posts":2,"posts":[{"id":"2","likes_hidden":true}]}}}`)
	var signals models.CreatorReviewSignals
	if err := json.Unmarshal(raw, &signals); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	signal := signals.Accounts["id"]
	if signal.Status != "ok" || signal.MeasuredPosts != 2 || len(signal.Posts) != 1 || !signal.Posts[0].LikesHidden {
		t.Fatalf("unexpected signal: %+v", signal)
	}
}

func strPtr(value string) *string { return &value }
