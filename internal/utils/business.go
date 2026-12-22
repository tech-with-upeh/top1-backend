package utils

import (
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"top1/internal/models"
)

var validBusinessIndustries = map[string]struct{}{
	"restaurant_hospitality": {},
	"fashion_beauty":         {},
	"ecommerce_consumer":     {},
	"technology_apps":        {},
	"events_entertainment":   {},
	"local_services":         {},
	"health_wellness":        {},
	"finance":                {},
	"education":              {},
	"other":                  {},
}

var validBusinessTypes = map[string]struct{}{
	"brand":  {},
	"agency": {},
	"other":  {},
}

var validCompanySizes = map[string]struct{}{
	"1-10":     {},
	"11-50":    {},
	"51-200":   {},
	"201-1000": {},
	"1000+":    {},
}

var validBusinessGoals = map[string]struct{}{
	"awareness": {},
	"sales":     {},
	"ugc":       {},
	"launch":    {},
	"community": {},
	"event":     {},
}

// NormalizeAndValidateBusinessOnboarding trims, defaults and validates a
// business onboarding payload. The server assigns the verification tier, so
// it is not part of the input.
func NormalizeAndValidateBusinessOnboarding(
	input models.BusinessOnboarding,
) (models.BusinessOnboarding, error) {
	var err error

	input.DisplayName, err = normalizeDisplayName(input.DisplayName)
	if err != nil {
		return input, err
	}

	input.Country, err = normalizeCountry("country", input.Country)
	if err != nil {
		return input, err
	}

	input.Timezone, err = normalizeTimezone(input.Timezone)
	if err != nil {
		return input, err
	}

	input.City, err = normalizeOptionalText("city", input.City, 80, false)
	if err != nil {
		return input, err
	}

	input.Description, err = normalizeOptionalText("description", input.Description, 500, true)
	if err != nil {
		return input, err
	}

	input.Industry, err = normalizeEnumValue("industry", input.Industry, validBusinessIndustries)
	if err != nil {
		return input, err
	}

	input.BusinessType, err = normalizeBusinessType(input.BusinessType)
	if err != nil {
		return input, err
	}

	input.Website, err = normalizeWebsite(input.Website)
	if err != nil {
		return input, err
	}

	input.CompanySize, err = normalizeEnumValue("company_size", input.CompanySize, validCompanySizes)
	if err != nil {
		return input, err
	}

	input.ContactRole, err = normalizeOptionalText("contact_role", input.ContactRole, 80, false)
	if err != nil {
		return input, err
	}

	input.Goals, err = normalizeEnumList("goals", input.Goals, validBusinessGoals, 1, 6)
	if err != nil {
		return input, err
	}

	input.TargetAudience, err = normalizeBusinessAudience(input.TargetAudience)
	if err != nil {
		return input, err
	}

	input.PreferredPlatforms, err = normalizePlatforms(input.PreferredPlatforms)
	if err != nil {
		return input, err
	}

	if len(input.PreferredNiches) > 0 {
		input.PreferredNiches, err = normalizeEnumList(
			"preferred_niches",
			input.PreferredNiches,
			validNiches,
			1,
			10,
		)
		if err != nil {
			return input, err
		}
	} else {
		input.PreferredNiches = []string{}
	}

	if len(input.PreferredContentFormats) > 0 {
		input.PreferredContentFormats, err = normalizeEnumList(
			"preferred_content_formats",
			input.PreferredContentFormats,
			validContentFormats,
			1,
			10,
		)
		if err != nil {
			return input, err
		}
	} else {
		input.PreferredContentFormats = []string{}
	}

	return input, nil
}

func normalizeBusinessType(value string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return "brand", nil
	}

	if _, ok := validBusinessTypes[value]; !ok {
		return "", validationError("business_type", fmt.Sprintf("unsupported value %q", value))
	}

	return value, nil
}

func normalizeEnumValue(
	field string,
	value string,
	allowed map[string]struct{},
) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return "", validationError(field, "is required")
	}
	if _, ok := allowed[value]; !ok {
		return "", validationError(field, fmt.Sprintf("unsupported value %q", value))
	}

	return value, nil
}

func normalizeOptionalText(
	field string,
	value *string,
	maxRunes int,
	allowNewlines bool,
) (*string, error) {
	if value == nil {
		return nil, nil
	}

	trimmed := strings.TrimSpace(*value)
	if trimmed == "" {
		return nil, nil
	}

	if utf8.RuneCountInString(trimmed) > maxRunes {
		return nil, validationError(field, fmt.Sprintf("must be %d characters or fewer", maxRunes))
	}

	if containsDisallowedControl(trimmed, allowNewlines) {
		return nil, validationError(field, "contains invalid characters")
	}

	return &trimmed, nil
}

func containsDisallowedControl(value string, allowNewlines bool) bool {
	for _, r := range value {
		if !unicode.IsControl(r) {
			continue
		}
		if allowNewlines && (r == '\n' || r == '\r' || r == '\t') {
			continue
		}
		return true
	}

	return false
}

func normalizeWebsite(value *string) (*string, error) {
	if value == nil {
		return nil, nil
	}

	raw := strings.TrimSpace(*value)
	if raw == "" {
		return nil, nil
	}
	if strings.ContainsAny(raw, " \t\r\n") {
		return nil, validationError("website", "must be a valid URL")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}

	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return nil, validationError("website", "must be a valid URL")
	}
	if parsed.Scheme != "https" {
		return nil, validationError("website", "must use https")
	}
	if parsed.User != nil {
		return nil, validationError("website", "must not contain credentials")
	}

	parsed.Fragment = ""
	normalized := parsed.String()

	return &normalized, nil
}

func normalizeBusinessAudience(
	audience *models.BusinessTargetAudience,
) (*models.BusinessTargetAudience, error) {
	if audience == nil {
		return nil, validationError("target_audience", "is required")
	}

	primary, err := normalizeCountry(
		"target_audience.primary_country",
		audience.PrimaryCountry,
	)
	if err != nil {
		return nil, err
	}

	if len(audience.OtherCountries) > 20 {
		return nil, validationError(
			"target_audience.other_countries",
			"at most 20 countries are allowed",
		)
	}

	otherCountries := make([]string, 0, len(audience.OtherCountries))
	seenCountries := map[string]struct{}{primary: {}}

	for _, country := range audience.OtherCountries {
		country, err = normalizeCountry("target_audience.other_countries", country)
		if err != nil {
			return nil, err
		}
		if _, exists := seenCountries[country]; exists {
			continue
		}
		seenCountries[country] = struct{}{}
		otherCountries = append(otherCountries, country)
	}

	ageRanges, err := normalizeEnumList(
		"target_audience.age_ranges",
		audience.AgeRanges,
		validAgeRanges,
		1,
		6,
	)
	if err != nil {
		return nil, err
	}

	languages, err := normalizeLanguages(audience.Languages)
	if err != nil {
		return nil, err
	}

	return &models.BusinessTargetAudience{
		PrimaryCountry: primary,
		OtherCountries: otherCountries,
		AgeRanges:      ageRanges,
		Languages:      languages,
	}, nil
}

func normalizePlatforms(values []string) ([]string, error) {
	if len(values) == 0 {
		return []string{}, nil
	}
	if len(values) > 10 {
		return nil, validationError("preferred_platforms", "at most 10 platforms are allowed")
	}

	normalized := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))

	for _, value := range values {
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" {
			continue
		}
		if _, ok := platformHosts[value]; !ok {
			return nil, validationError(
				"preferred_platforms",
				fmt.Sprintf("unsupported platform %q", value),
			)
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		normalized = append(normalized, value)
	}

	return normalized, nil
}
