package utils

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"top1/internal/models"
)

func TestNormalizeAndValidateBusinessOnboarding(t *testing.T) {
	city := "  Lagos  "
	description := "  Modern Nigerian comfort food.  "
	contactRole := "  Marketing Lead  "
	website := "adaskitchen.example"

	input := models.BusinessOnboarding{
		DisplayName: "  Ada's Kitchen  ",
		Country:     "ng",
		City:        &city,
		Timezone:    "Africa/Lagos",
		Description: &description,
		Industry:    " Restaurant_Hospitality ",
		Website:     &website,
		CompanySize: "11-50",
		ContactRole: &contactRole,
		Goals:       []string{" Awareness ", "UGC", "awareness"},
		TargetAudience: &models.BusinessTargetAudience{
			PrimaryCountry: "ng",
			OtherCountries: []string{"gh", "GH", "NG"},
			AgeRanges:      []string{"18-24", "25-34"},
			Languages:      []string{"en", "en"},
		},
		PreferredPlatforms:      []string{"Instagram", "tiktok", "instagram"},
		PreferredNiches:         []string{"Food", "food"},
		PreferredContentFormats: []string{"Short_Video"},
	}

	got, err := NormalizeAndValidateBusinessOnboarding(input)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}

	if got.DisplayName != "Ada's Kitchen" {
		t.Fatalf("display name = %q", got.DisplayName)
	}
	if got.Country != "NG" {
		t.Fatalf("country = %q", got.Country)
	}
	if got.City == nil || *got.City != "Lagos" {
		t.Fatalf("city = %v", got.City)
	}
	if got.Description == nil || *got.Description != "Modern Nigerian comfort food." {
		t.Fatalf("description = %v", got.Description)
	}
	if got.Industry != "restaurant_hospitality" {
		t.Fatalf("industry = %q", got.Industry)
	}
	if got.BusinessType != "brand" {
		t.Fatalf("business type = %q", got.BusinessType)
	}
	if got.Website == nil || *got.Website != "https://adaskitchen.example" {
		t.Fatalf("website = %v", got.Website)
	}
	if got.ContactRole == nil || *got.ContactRole != "Marketing Lead" {
		t.Fatalf("contact role = %v", got.ContactRole)
	}
	if !reflect.DeepEqual(got.Goals, []string{"awareness", "ugc"}) {
		t.Fatalf("goals = %v", got.Goals)
	}
	if got.TargetAudience == nil {
		t.Fatal("audience is nil")
	}
	if got.TargetAudience.PrimaryCountry != "NG" {
		t.Fatalf("primary country = %q", got.TargetAudience.PrimaryCountry)
	}
	if !reflect.DeepEqual(got.TargetAudience.OtherCountries, []string{"GH"}) {
		t.Fatalf("other countries = %v", got.TargetAudience.OtherCountries)
	}
	if !reflect.DeepEqual(got.TargetAudience.Languages, []string{"en"}) {
		t.Fatalf("languages = %v", got.TargetAudience.Languages)
	}
	if !reflect.DeepEqual(got.PreferredPlatforms, []string{"instagram", "tiktok"}) {
		t.Fatalf("platforms = %v", got.PreferredPlatforms)
	}
	if !reflect.DeepEqual(got.PreferredNiches, []string{"food"}) {
		t.Fatalf("niches = %v", got.PreferredNiches)
	}
	if !reflect.DeepEqual(got.PreferredContentFormats, []string{"short_video"}) {
		t.Fatalf("formats = %v", got.PreferredContentFormats)
	}
}

func TestNormalizeAndValidateBusinessOnboardingDefaults(t *testing.T) {
	got, err := NormalizeAndValidateBusinessOnboarding(validBusinessOnboarding())
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}

	if got.BusinessType != "brand" {
		t.Fatalf("business type = %q", got.BusinessType)
	}
	if !reflect.DeepEqual(got.TargetAudience.Languages, []string{"en"}) {
		t.Fatalf("languages = %v", got.TargetAudience.Languages)
	}
	if got.PreferredPlatforms == nil || len(got.PreferredPlatforms) != 0 {
		t.Fatalf("platforms = %v", got.PreferredPlatforms)
	}
	if got.PreferredNiches == nil || len(got.PreferredNiches) != 0 {
		t.Fatalf("niches = %v", got.PreferredNiches)
	}
	if got.PreferredContentFormats == nil || len(got.PreferredContentFormats) != 0 {
		t.Fatalf("formats = %v", got.PreferredContentFormats)
	}
}

func TestNormalizeAndValidateBusinessOnboardingRejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name      string
		mutate    func(*models.BusinessOnboarding)
		wantField string
	}{
		{
			name: "missing display name",
			mutate: func(input *models.BusinessOnboarding) {
				input.DisplayName = "  "
			},
			wantField: "display_name",
		},
		{
			name: "invalid country",
			mutate: func(input *models.BusinessOnboarding) {
				input.Country = "XX"
			},
			wantField: "country",
		},
		{
			name: "invalid timezone",
			mutate: func(input *models.BusinessOnboarding) {
				input.Timezone = "Mars/Olympus"
			},
			wantField: "timezone",
		},
		{
			name: "invalid industry",
			mutate: func(input *models.BusinessOnboarding) {
				input.Industry = "space_travel"
			},
			wantField: "industry",
		},
		{
			name: "invalid business type",
			mutate: func(input *models.BusinessOnboarding) {
				input.BusinessType = "nonprofit"
			},
			wantField: "business_type",
		},
		{
			name: "invalid company size",
			mutate: func(input *models.BusinessOnboarding) {
				input.CompanySize = "huge"
			},
			wantField: "company_size",
		},
		{
			name: "missing goals",
			mutate: func(input *models.BusinessOnboarding) {
				input.Goals = nil
			},
			wantField: "goals",
		},
		{
			name: "invalid goal",
			mutate: func(input *models.BusinessOnboarding) {
				input.Goals = []string{"vibes"}
			},
			wantField: "goals",
		},
		{
			name: "too many goals",
			mutate: func(input *models.BusinessOnboarding) {
				input.Goals = []string{
					"awareness", "sales", "ugc", "launch", "community", "event", "awareness",
				}
			},
			wantField: "goals",
		},
		{
			name: "missing audience",
			mutate: func(input *models.BusinessOnboarding) {
				input.TargetAudience = nil
			},
			wantField: "target_audience",
		},
		{
			name: "invalid age range",
			mutate: func(input *models.BusinessOnboarding) {
				input.TargetAudience.AgeRanges = []string{"12-17"}
			},
			wantField: "target_audience.age_ranges",
		},
		{
			name: "invalid website",
			mutate: func(input *models.BusinessOnboarding) {
				value := "http://adaskitchen.example"
				input.Website = &value
			},
			wantField: "website",
		},
		{
			name: "invalid platform",
			mutate: func(input *models.BusinessOnboarding) {
				input.PreferredPlatforms = []string{"myspace"}
			},
			wantField: "preferred_platforms",
		},
		{
			name: "description too long",
			mutate: func(input *models.BusinessOnboarding) {
				value := strings.Repeat("a", 501)
				input.Description = &value
			},
			wantField: "description",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := validBusinessOnboarding()
			test.mutate(&input)

			_, err := NormalizeAndValidateBusinessOnboarding(input)
			if err == nil {
				t.Fatal("expected validation error")
			}

			var validationErr *ValidationError
			if !errors.As(err, &validationErr) {
				t.Fatalf("expected ValidationError, got %T", err)
			}
			if validationErr.Field != test.wantField {
				t.Fatalf("field = %q, want %q", validationErr.Field, test.wantField)
			}
		})
	}
}

func validBusinessOnboarding() models.BusinessOnboarding {
	return models.BusinessOnboarding{
		DisplayName: "Ada's Kitchen",
		Country:     "NG",
		Timezone:    "Africa/Lagos",
		Industry:    "restaurant_hospitality",
		CompanySize: "11-50",
		Goals:       []string{"awareness", "ugc"},
		TargetAudience: &models.BusinessTargetAudience{
			PrimaryCountry: "NG",
			AgeRanges:      []string{"18-24", "25-34"},
		},
	}
}
