package utils

import (
	"fmt"
	"net/url"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode"
	"unicode/utf8"

	"top1/internal/models"

	"golang.org/x/text/language"
)

type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string {
	if e.Field == "" {
		return e.Message
	}
	return e.Field + ": " + e.Message
}

func validationError(field, message string) error {
	return &ValidationError{Field: field, Message: message}
}

var validNiches = map[string]struct{}{
	"technology":    {},
	"gaming":        {},
	"lifestyle":     {},
	"education":     {},
	"fashion":       {},
	"beauty":        {},
	"food":          {},
	"entertainment": {},
	"comedy":        {},
	"sports":        {},
	"travel":        {},
	"finance":       {},
	"health":        {},
	"music":         {},
	"family":        {},
	"diy":           {},
	"business":      {},
	"art":           {},
	"automotive":    {},
	"pets":          {},
	"news":          {},
}

var validContentFormats = map[string]struct{}{
	"short_video":     {},
	"livestream":      {},
	"long_video":      {},
	"photography":     {},
	"podcast":         {},
	"written_content": {},
}

var validAgeRanges = map[string]struct{}{
	"18-24": {},
	"25-34": {},
	"35-44": {},
	"45-54": {},
	"55-64": {},
	"65+":   {},
}

var platformHosts = map[string][]string{
	"tiktok":    {"tiktok.com"},
	"instagram": {"instagram.com"},
	"youtube":   {"youtube.com", "youtu.be"},
	"x":         {"x.com", "twitter.com"},
	"facebook":  {"facebook.com", "fb.com"},
	"twitch":    {"twitch.tv"},
	"linkedin":  {"linkedin.com"},
	"snapchat":  {"snapchat.com"},
	"pinterest": {"pinterest.com"},
	"threads":   {"threads.net", "threads.com"},
}

func NormalizeAndValidateCreatorOnboarding(
	input models.CreatorOnboarding,
) (models.CreatorOnboarding, error) {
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

	input.ContentLanguages, err = normalizeLanguages(input.ContentLanguages)
	if err != nil {
		return input, err
	}

	input.Niches, err = normalizeEnumList("niches", input.Niches, validNiches, 1, 10)
	if err != nil {
		return input, err
	}

	input.ContentFormats, err = normalizeEnumList(
		"content_formats",
		input.ContentFormats,
		validContentFormats,
		1,
		10,
	)
	if err != nil {
		return input, err
	}

	if len(input.SocialAccounts) == 0 {
		return input, validationError("social_accounts", "at least one social account is required")
	}
	if len(input.SocialAccounts) > 10 {
		return input, validationError("social_accounts", "at most 10 social accounts are allowed")
	}

	seenAccounts := make(map[string]struct{}, len(input.SocialAccounts))

	for i := range input.SocialAccounts {
		account, err := normalizeSocialAccount(i, input.SocialAccounts[i])
		if err != nil {
			return input, err
		}

		key := strings.ToLower(account.Platform + ":" + account.Handle)
		if _, exists := seenAccounts[key]; exists {
			return input, validationError(
				fmt.Sprintf("social_accounts[%d].handle", i),
				"duplicate social account",
			)
		}
		seenAccounts[key] = struct{}{}

		input.SocialAccounts[i] = account
	}

	if input.Audience != nil {
		audience, err := normalizeAudience(input.Audience)
		if err != nil {
			return input, err
		}
		input.Audience = audience
	}

	return input, nil
}

func normalizeDisplayName(value string) (string, error) {
	value = strings.TrimSpace(value)

	if value == "" {
		return "", validationError("display_name", "display name is required")
	}
	if utf8.RuneCountInString(value) > 60 {
		return "", validationError("display_name", "display name must be 60 characters or fewer")
	}
	if strings.ContainsFunc(value, unicode.IsControl) {
		return "", validationError("display_name", "display name contains invalid characters")
	}

	return value, nil
}

func normalizeCountry(field, value string) (string, error) {
	value = strings.ToUpper(strings.TrimSpace(value))

	if len(value) != 2 {
		return "", validationError(field, "must be a two-letter country code")
	}

	tag, err := language.Parse("und-" + value)
	if err != nil {
		return "", validationError(field, "invalid country code")
	}

	region, _ := tag.Region()
	if !region.IsCountry() || region.String() != value {
		return "", validationError(field, "invalid country code")
	}

	return value, nil
}

func normalizeTimezone(value string) (string, error) {
	value = strings.TrimSpace(value)

	if value == "" {
		return "", validationError("timezone", "timezone is required")
	}
	if len(value) > 64 {
		return "", validationError("timezone", "timezone is too long")
	}
	if value == "Local" {
		return "", validationError("timezone", "timezone must be an IANA timezone")
	}
	if _, err := time.LoadLocation(value); err != nil {
		return "", validationError("timezone", "invalid IANA timezone")
	}

	return value, nil
}

func normalizeLanguages(values []string) ([]string, error) {
	if len(values) == 0 {
		return []string{"en"}, nil
	}
	if len(values) > 10 {
		return nil, validationError("content_languages", "at most 10 languages are allowed")
	}

	normalized := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))

	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}

		tag, err := language.Parse(value)
		if err != nil || tag == language.Und {
			return nil, validationError(
				"content_languages",
				fmt.Sprintf("invalid language %q", value),
			)
		}

		value = tag.String()
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		normalized = append(normalized, value)
	}

	if len(normalized) == 0 {
		return []string{"en"}, nil
	}

	return normalized, nil
}

func normalizeEnumList(
	field string,
	values []string,
	allowed map[string]struct{},
	minCount, maxCount int,
) ([]string, error) {
	if len(values) < minCount {
		return nil, validationError(field, fmt.Sprintf("at least %d value is required", minCount))
	}
	if len(values) > maxCount {
		return nil, validationError(field, fmt.Sprintf("at most %d values are allowed", maxCount))
	}

	normalized := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))

	for _, value := range values {
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" {
			continue
		}

		if _, ok := allowed[value]; !ok {
			return nil, validationError(field, fmt.Sprintf("unsupported value %q", value))
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		normalized = append(normalized, value)
	}

	if len(normalized) < minCount {
		return nil, validationError(field, fmt.Sprintf("at least %d value is required", minCount))
	}

	return normalized, nil
}

func normalizeSocialAccount(
	index int,
	account models.CreatorSocialAccountInput,
) (models.CreatorSocialAccountInput, error) {
	fieldPrefix := fmt.Sprintf("social_accounts[%d]", index)

	account.Platform = strings.ToLower(strings.TrimSpace(account.Platform))
	if _, ok := platformHosts[account.Platform]; !ok {
		return account, validationError(
			fieldPrefix+".platform",
			fmt.Sprintf("unsupported platform %q", account.Platform),
		)
	}

	account.Handle = strings.TrimSpace(account.Handle)
	if account.Handle == "" || len(account.Handle) > 100 {
		return account, validationError(
			fieldPrefix+".handle",
			"handle must be between 1 and 100 characters",
		)
	}
	if strings.ContainsAny(account.Handle, " \t\r\n") {
		return account, validationError(fieldPrefix+".handle", "handle must not contain spaces")
	}

	account.ProfileURL = strings.TrimSpace(account.ProfileURL)
	if err := validatePlatformURL(account.ProfileURL, account.Platform); err != nil {
		return account, validationError(fieldPrefix+".profile_url", err.Error())
	}

	if len(account.BestPosts) < 3 {
		return account, validationError(
			fieldPrefix+".best_posts",
			"at least 3 best post links are required",
		)
	}
	if len(account.BestPosts) > 10 {
		return account, validationError(
			fieldPrefix+".best_posts",
			"at most 10 best post links are allowed",
		)
	}

	posts := make([]string, 0, len(account.BestPosts))
	seenPosts := make(map[string]struct{}, len(account.BestPosts))

	for _, post := range account.BestPosts {
		post = strings.TrimSpace(post)
		if err := validatePlatformURL(post, account.Platform); err != nil {
			return account, validationError(
				fieldPrefix+".best_posts",
				err.Error(),
			)
		}
		if _, exists := seenPosts[post]; exists {
			continue
		}
		seenPosts[post] = struct{}{}
		posts = append(posts, post)
	}

	if len(posts) < 3 {
		return account, validationError(
			fieldPrefix+".best_posts",
			"at least 3 unique best post links are required",
		)
	}
	account.BestPosts = posts

	if len(account.Niches) > 0 {
		niches, err := normalizeEnumList(
			fieldPrefix+".niches",
			account.Niches,
			validNiches,
			1,
			10,
		)
		if err != nil {
			return account, err
		}
		account.Niches = niches
	}

	if len(account.ContentFormats) > 0 {
		formats, err := normalizeEnumList(
			fieldPrefix+".content_formats",
			account.ContentFormats,
			validContentFormats,
			1,
			10,
		)
		if err != nil {
			return account, err
		}
		account.ContentFormats = formats
	}

	return account, nil
}

func normalizeAudience(audience *models.CreatorAudience) (*models.CreatorAudience, error) {
	primary, err := normalizeCountry("audience.primary_country", audience.PrimaryCountry)
	if err != nil {
		return nil, err
	}
	audience.PrimaryCountry = primary

	otherCountries := make([]string, 0, len(audience.OtherCountries))
	seenCountries := map[string]struct{}{primary: {}}

	for _, country := range audience.OtherCountries {
		country, err = normalizeCountry("audience.other_countries", country)
		if err != nil {
			return nil, err
		}
		if _, exists := seenCountries[country]; exists {
			continue
		}
		seenCountries[country] = struct{}{}
		otherCountries = append(otherCountries, country)
	}
	audience.OtherCountries = otherCountries

	ageRanges, err := normalizeEnumList(
		"audience.age_ranges",
		audience.AgeRanges,
		validAgeRanges,
		1,
		6,
	)
	if err != nil {
		return nil, err
	}
	audience.AgeRanges = ageRanges

	return audience, nil
}

func validatePlatformURL(rawURL string, platform string) error {
	if rawURL == "" {
		return fmt.Errorf("URL is required")
	}

	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" {
		return fmt.Errorf("invalid URL")
	}
	if parsed.Scheme != "https" {
		return fmt.Errorf("URL must use https")
	}
	if parsed.User != nil {
		return fmt.Errorf("URL must not contain credentials")
	}

	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return fmt.Errorf("invalid URL host")
	}

	for _, allowedHost := range platformHosts[platform] {
		if host == allowedHost || strings.HasSuffix(host, "."+allowedHost) {
			return nil
		}
	}

	return fmt.Errorf("URL must belong to the selected platform")
}
