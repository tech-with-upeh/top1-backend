package flutterwave

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

type parseRoundMode int

const (
	roundReject parseRoundMode = iota
	roundHalfUp
	roundCeil
)

func isStablecoinAsset(currency string) bool {
	switch strings.ToUpper(strings.TrimSpace(currency)) {
	case "USDT", "USDC", "RLUSD":
		return true
	default:
		return false
	}
}

func assetDecimals(currency string) int {
	if isStablecoinAsset(currency) {
		return 6
	}
	return 2
}

func isValidAssetCurrency(currency string) bool {
	if len(currency) < 3 || len(currency) > 16 {
		return false
	}
	for i := 0; i < len(currency); i++ {
		ch := currency[i]
		if (ch < 'A' || ch > 'Z') && (ch < '0' || ch > '9') {
			return false
		}
	}
	return true
}

// formatMinorAmount converts integer minor units into an exact decimal major
// unit JSON number string without floating point arithmetic.
func formatMinorAmount(amountMinor int64, currency string) (string, error) {
	if amountMinor <= 0 {
		return "", fmt.Errorf("%w: amount must be positive", ErrInvalidRequest)
	}
	decimals := assetDecimals(currency)
	factor := pow10(decimals)
	whole := amountMinor / factor
	fraction := amountMinor % factor
	if fraction == 0 {
		return strconv.FormatInt(whole, 10), nil
	}
	raw := fmt.Sprintf("%0*d", decimals, fraction)
	raw = strings.TrimRight(raw, "0")
	return strconv.FormatInt(whole, 10) + "." + raw, nil
}

func pow10(decimals int) int64 {
	value := int64(1)
	for i := 0; i < decimals; i++ {
		value *= 10
	}
	return value
}

func parseDecimalMinor(raw json.RawMessage, decimals int, mode parseRoundMode) (int64, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return 0, nil
	}
	if strings.HasPrefix(trimmed, "\"") {
		var value string
		if err := json.Unmarshal([]byte(trimmed), &value); err != nil {
			return 0, err
		}
		trimmed = strings.TrimSpace(value)
	}
	return parseDecimalStringMinor(trimmed, decimals, mode)
}

func parseDecimalStringMinor(trimmed string, decimals int, mode parseRoundMode) (int64, error) {
	if trimmed == "" || strings.HasPrefix(trimmed, "-") || strings.HasPrefix(trimmed, "+") {
		return 0, fmt.Errorf("invalid decimal amount")
	}
	if decimals < 0 || decimals > 9 {
		return 0, fmt.Errorf("invalid decimal precision")
	}
	if strings.Count(trimmed, ".") > 1 {
		return 0, fmt.Errorf("invalid decimal amount")
	}
	whole := trimmed
	fraction := ""
	if dot := strings.IndexByte(trimmed, '.'); dot >= 0 {
		whole = trimmed[:dot]
		fraction = trimmed[dot+1:]
		if whole == "" || fraction == "" {
			return 0, fmt.Errorf("invalid decimal amount")
		}
	}
	if whole == "" {
		whole = "0"
	}
	for i := 0; i < len(whole); i++ {
		if whole[i] < '0' || whole[i] > '9' {
			return 0, fmt.Errorf("invalid decimal amount")
		}
	}
	for i := 0; i < len(fraction); i++ {
		if fraction[i] < '0' || fraction[i] > '9' {
			return 0, fmt.Errorf("invalid decimal amount")
		}
	}

	factor := pow10(decimals)
	var wholeValue int64
	for i := 0; i < len(whole); i++ {
		digit := int64(whole[i] - '0')
		if wholeValue > (math.MaxInt64-digit)/10 {
			return 0, fmt.Errorf("amount overflow")
		}
		wholeValue = wholeValue*10 + digit
	}
	if wholeValue > math.MaxInt64/factor {
		return 0, fmt.Errorf("amount overflow")
	}
	minor := wholeValue * factor
	place := factor / 10
	for i := 0; i < decimals; i++ {
		digit := int64(0)
		if i < len(fraction) {
			digit = int64(fraction[i] - '0')
		}
		if digit > 0 && minor > math.MaxInt64-digit*place {
			return 0, fmt.Errorf("amount overflow")
		}
		minor += digit * place
		place /= 10
	}

	hasDropped := false
	for i := decimals; i < len(fraction); i++ {
		if fraction[i] != '0' {
			hasDropped = true
			break
		}
	}
	if hasDropped {
		switch mode {
		case roundReject:
			return 0, fmt.Errorf("amount has fractions smaller than minor units")
		case roundHalfUp:
			if decimals < len(fraction) && fraction[decimals] >= '5' {
				if minor == math.MaxInt64 {
					return 0, fmt.Errorf("amount overflow")
				}
				minor++
			}
		case roundCeil:
			if minor == math.MaxInt64 {
				return 0, fmt.Errorf("amount overflow")
			}
			minor++
		}
	}
	return minor, nil
}
