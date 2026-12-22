package services

import (
	"math"
	"sort"
	"time"

	"top1/internal/models"
	"top1/internal/services/sociallens"
)

// Scoring constants. The score is 0-100:
//
//	40% reach     log-scaled total followers (100 -> 0, 10M -> 40)
//	40% views     log-scaled average views of the latest posts (10 -> 0, 10M -> 40)
//	20% engagement average interaction rate (0% -> 0, 10%+ -> 20)
const (
	creatorScoreFollowersMax  = 40.0
	creatorScoreViewsMax      = 40.0
	creatorScoreEngagementMax = 20.0

	creatorFollowersFloorLog = 2.0 // 10^2 = 100 followers
	creatorFollowersCeilLog  = 7.0 // 10^7 = 10M followers
	creatorViewsFloorLog     = 1.0 // 10^1 = 10 average views
	creatorViewsCeilLog      = 7.0 // 10^7 = 10M average views
	creatorEngagementCeil    = 10.0

	creatorTierNanoMaxFollowers  int64 = 10_000
	creatorTierMicroMaxFollowers int64 = 100_000
	creatorTierMidMaxFollowers   int64 = 500_000
	creatorTierMacroMaxFollowers int64 = 1_000_000

	creatorRecentPostsLimit = 3
)

type creatorAccountMetric struct {
	Followers      int64
	AverageViews   *int64
	EngagementRate *float64
}

// scoreCreatorMetrics computes the overall score, tier and an explainable
// breakdown. partial is copied to the breakdown and does not change the math;
// partial scores are shown to reviewers but never auto-decided.
func scoreCreatorMetrics(
	accounts []creatorAccountMetric,
	partial bool,
) (int, string, models.CreatorScoreBreakdown) {
	breakdown := models.CreatorScoreBreakdown{Partial: partial}
	if len(accounts) == 0 {
		return 0, "", breakdown
	}

	var totalFollowers int64
	var largestFollowers int64
	var viewsSum int64
	var viewsCount int
	var engagementSum float64
	var engagementCount int

	for _, account := range accounts {
		if account.Followers > 0 {
			totalFollowers += account.Followers
		}
		if account.Followers > largestFollowers {
			largestFollowers = account.Followers
		}
		if account.AverageViews != nil {
			viewsSum += *account.AverageViews
			viewsCount++
		}
		if account.EngagementRate != nil {
			engagementSum += *account.EngagementRate
			engagementCount++
		}
	}

	var averageViews int64
	if viewsCount > 0 {
		averageViews = viewsSum / int64(viewsCount)
	}

	var averageEngagement float64
	if engagementCount > 0 {
		averageEngagement = engagementSum / float64(engagementCount)
	}

	followersScore := logNormalized(totalFollowers, creatorFollowersFloorLog, creatorFollowersCeilLog) * creatorScoreFollowersMax
	viewsScore := logNormalized(averageViews, creatorViewsFloorLog, creatorViewsCeilLog) * creatorScoreViewsMax
	engagementScore := clampFloat(averageEngagement, 0, creatorEngagementCeil) / creatorEngagementCeil * creatorScoreEngagementMax

	total := int(math.Round(followersScore + viewsScore + engagementScore))
	total = int(clampFloat(float64(total), 0, 100))

	breakdown.FollowersScore = round2(followersScore)
	breakdown.ViewsScore = round2(viewsScore)
	breakdown.EngagementScore = round2(engagementScore)
	breakdown.Total = total
	breakdown.TotalFollowers = totalFollowers
	breakdown.AverageViews = averageViews
	breakdown.EngagementRate = round2(averageEngagement)

	return total, creatorTierFromFollowers(largestFollowers), breakdown
}

func creatorTierFromFollowers(followers int64) string {
	switch {
	case followers < creatorTierNanoMaxFollowers:
		return models.CreatorTierNano
	case followers < creatorTierMicroMaxFollowers:
		return models.CreatorTierMicro
	case followers < creatorTierMidMaxFollowers:
		return models.CreatorTierMid
	case followers < creatorTierMacroMaxFollowers:
		return models.CreatorTierMacro
	default:
		return models.CreatorTierMega
	}
}

// computePostMetrics derives average views and engagement rate from a
// creator's recent posts.
//
//   - average views: mean of non-null `views` counters. Instagram photo posts
//     and hidden-like posts have null views and are excluded. nil when no post
//     exposes views.
//   - engagement rate: mean over posts of (likes + comments + shares) / views
//   - 100, falling back to interactions / followers * 100 when a post has no
//     view counter. Clamped to 0..100 and rounded to 2 decimals.
//   - measuredViews: number of posts that contributed a view count.
func computePostMetrics(
	posts []sociallens.Post,
	followers int64,
) (averageViews *int64, engagementRate *float64, measuredViews int) {
	if len(posts) == 0 {
		return nil, nil, 0
	}

	var viewsTotal int64
	var rates []float64

	for _, post := range posts {
		if post.Views != nil {
			viewsTotal += *post.Views
			measuredViews++
		}

		interactions, hasInteractions := postInteractions(post)
		if !hasInteractions {
			continue
		}

		switch {
		case post.Views != nil && *post.Views > 0:
			rates = append(rates, clampFloat(float64(interactions)/float64(*post.Views)*100, 0, 100))
		case followers > 0:
			rates = append(rates, clampFloat(float64(interactions)/float64(followers)*100, 0, 100))
		}
	}

	if measuredViews > 0 {
		value := viewsTotal / int64(measuredViews)
		averageViews = &value
	}

	if len(rates) > 0 {
		var sum float64
		for _, rate := range rates {
			sum += rate
		}
		value := round2(sum / float64(len(rates)))
		engagementRate = &value
	}

	return averageViews, engagementRate, measuredViews
}

func postInteractions(post sociallens.Post) (int64, bool) {
	var total int64
	hasInteractions := false

	for _, counter := range []*int64{post.Likes, post.Comments, post.Shares} {
		if counter != nil {
			total += *counter
			hasInteractions = true
		}
	}

	return total, hasInteractions
}

// latestPosts orders the provider's posts by published_at descending (posts
// without a date keep their relative order after dated ones) and keeps the
// newest limit posts.
func latestPosts(posts []sociallens.Post, limit int) []sociallens.Post {
	if limit <= 0 || len(posts) == 0 {
		return nil
	}

	ordered := make([]sociallens.Post, len(posts))
	copy(ordered, posts)

	sort.SliceStable(ordered, func(i, j int) bool {
		left := parseProviderTime(ordered[i].PublishedAt)
		right := parseProviderTime(ordered[j].PublishedAt)

		switch {
		case left == nil && right == nil:
			return false
		case left == nil:
			return false
		case right == nil:
			return true
		default:
			return left.After(*right)
		}
	})

	if len(ordered) > limit {
		ordered = ordered[:limit]
	}

	return ordered
}

func parseProviderTime(raw *string) *time.Time {
	if raw == nil {
		return nil
	}

	value := *raw
	if value == "" {
		return nil
	}

	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02",
	} {
		if parsed, err := time.Parse(layout, value); err == nil {
			utc := parsed.UTC()
			return &utc
		}
	}

	return nil
}

func logNormalized(value int64, floorLog, ceilLog float64) float64 {
	if value <= 0 {
		return 0
	}

	logValue := math.Log10(float64(value))
	return clampFloat((logValue-floorLog)/(ceilLog-floorLog), 0, 1)
}

func clampFloat(value, min, max float64) float64 {
	if value < min {
		return min
	}
	if value > max {
		return max
	}
	return value
}

func round2(value float64) float64 {
	return math.Round(value*100) / 100
}
