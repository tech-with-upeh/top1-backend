package utils

import (
	"errors"
	"testing"

	"top1/internal/models"
)

func validCreatorOnboarding() models.CreatorOnboarding {
	return models.CreatorOnboarding{
		DisplayName:      "  JohnTech  ",
		Country:          "ng",
		Timezone:         "Africa/Lagos",
		ContentLanguages: []string{"EN"},
		Niches:           []string{"Technology", "gaming", "technology"},
		ContentFormats:   []string{"short_video"},
		SocialAccounts: []models.CreatorSocialAccountInput{
			{
				Platform:   "TikTok",
				Handle:     "@johntech",
				ProfileURL: "https://www.tiktok.com/@johntech",
				BestPosts: []string{
					"https://www.tiktok.com/@johntech/video/1",
					"https://www.tiktok.com/@johntech/video/2",
					"https://www.tiktok.com/@johntech/video/3",
				},
				Niches:         []string{"Gaming"},
				ContentFormats: []string{"short_video"},
			},
		},
		Audience: &models.CreatorAudience{
			PrimaryCountry: "ng",
			OtherCountries: []string{"US", "NG", "us"},
			AgeRanges:      []string{"18-24", "25-34"},
		},
	}
}

func TestNormalizeAndValidateCreatorOnboarding(t *testing.T) {
	input, err := NormalizeAndValidateCreatorOnboarding(validCreatorOnboarding())
	if err != nil {
		t.Fatalf("valid input rejected: %v", err)
	}

	if input.DisplayName != "JohnTech" {
		t.Fatalf("display name = %q", input.DisplayName)
	}
	if input.Country != "NG" {
		t.Fatalf("country = %q", input.Country)
	}
	if len(input.ContentLanguages) != 1 || input.ContentLanguages[0] != "en" {
		t.Fatalf("languages = %#v", input.ContentLanguages)
	}
	if len(input.Niches) != 2 {
		t.Fatalf("niches = %#v", input.Niches)
	}
	if input.SocialAccounts[0].Platform != "tiktok" {
		t.Fatalf("platform = %q", input.SocialAccounts[0].Platform)
	}
	if input.Audience == nil || input.Audience.PrimaryCountry != "NG" {
		t.Fatalf("audience = %#v", input.Audience)
	}
	if len(input.Audience.OtherCountries) != 1 || input.Audience.OtherCountries[0] != "US" {
		t.Fatalf("other countries = %#v", input.Audience.OtherCountries)
	}
}

func TestCreatorOnboardingValidationFailures(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*models.CreatorOnboarding)
		field  string
	}{
		{
			name: "empty display name",
			mutate: func(input *models.CreatorOnboarding) {
				input.DisplayName = "   "
			},
			field: "display_name",
		},
		{
			name: "invalid country",
			mutate: func(input *models.CreatorOnboarding) {
				input.Country = "ZZ"
			},
			field: "country",
		},
		{
			name: "invalid timezone",
			mutate: func(input *models.CreatorOnboarding) {
				input.Timezone = "Mars/Olympus"
			},
			field: "timezone",
		},
		{
			name: "invalid language",
			mutate: func(input *models.CreatorOnboarding) {
				input.ContentLanguages = []string{"zz"}
			},
			field: "content_languages",
		},
		{
			name: "unsupported niche",
			mutate: func(input *models.CreatorOnboarding) {
				input.Niches = []string{"underwater basket weaving"}
			},
			field: "niches",
		},
		{
			name: "unsupported platform",
			mutate: func(input *models.CreatorOnboarding) {
				input.SocialAccounts[0].Platform = "myspace"
			},
			field: "social_accounts[0].platform",
		},
		{
			name: "wrong post domain",
			mutate: func(input *models.CreatorOnboarding) {
				input.SocialAccounts[0].BestPosts = []string{
					"https://www.instagram.com/p/1",
					"https://www.instagram.com/p/2",
					"https://www.instagram.com/p/3",
				}
			},
			field: "social_accounts[0].best_posts",
		},
		{
			name: "duplicate best posts",
			mutate: func(input *models.CreatorOnboarding) {
				input.SocialAccounts[0].BestPosts = []string{
					"https://www.tiktok.com/@johntech/video/1",
					"https://www.tiktok.com/@johntech/video/1",
					"https://www.tiktok.com/@johntech/video/2",
				}
			},
			field: "social_accounts[0].best_posts",
		},
		{
			name: "duplicate social account",
			mutate: func(input *models.CreatorOnboarding) {
				input.SocialAccounts = append(
					input.SocialAccounts,
					input.SocialAccounts[0],
				)
			},
			field: "social_accounts[1].handle",
		},
		{
			name: "invalid audience age range",
			mutate: func(input *models.CreatorOnboarding) {
				input.Audience.AgeRanges = []string{"under 18"}
			},
			field: "audience.age_ranges",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := validCreatorOnboarding()
			tc.mutate(&input)

			_, err := NormalizeAndValidateCreatorOnboarding(input)
			if err == nil {
				t.Fatal("expected validation error")
			}

			var validationErr *ValidationError
			if !errors.As(err, &validationErr) {
				t.Fatalf("expected ValidationError, got %T: %v", err, err)
			}
			if validationErr.Field != tc.field {
				t.Fatalf("field = %q, want %q", validationErr.Field, tc.field)
			}
		})
	}
}
