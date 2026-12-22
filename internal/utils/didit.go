package utils

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
)

// CanonicalJSON reproduces the exact byte string Didit signs for
// X-Signature-V2: whole-number floats are shortened (1.0 -> 1), object keys
// are sorted lexicographically, array order is preserved, and the result is
// encoded like JavaScript's JSON.stringify (no HTML escaping, unescaped
// U+2028/U+2029).
func CanonicalJSON(raw []byte) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()

	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}

	value = shortenFloats(value)

	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)

	if err := encoder.Encode(value); err != nil {
		return nil, err
	}

	canonical := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	canonical = bytes.ReplaceAll(canonical, []byte(`\u2028`), []byte("\u2028"))
	canonical = bytes.ReplaceAll(canonical, []byte(`\u2029`), []byte("\u2029"))

	return canonical, nil
}

func shortenFloats(value any) any {
	switch typed := value.(type) {
	case []any:
		for index := range typed {
			typed[index] = shortenFloats(typed[index])
		}
		return typed

	case map[string]any:
		for key := range typed {
			typed[key] = shortenFloats(typed[key])
		}
		return typed

	case json.Number:
		raw := typed.String()
		if !strings.ContainsAny(raw, ".eE") {
			return typed
		}

		parsed, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsInf(parsed, 0) || math.IsNaN(parsed) {
			return typed
		}

		if parsed == math.Trunc(parsed) && math.Abs(parsed) < 1e15 {
			return json.Number(strconv.FormatInt(int64(parsed), 10))
		}

		// Drop trailing zeros the way JSON.stringify does (0.50 -> 0.5).
		// Exponent-form values are rare in decision payloads; they keep their
		// original encoding.
		return json.Number(strconv.FormatFloat(parsed, 'f', -1, 64))
	}

	return value
}

// VerifyDiditSignature compares the expected HMAC-SHA256 hex digest with the
// X-Signature-V2 header in constant time.
func VerifyDiditSignature(secret string, body []byte, signature string) bool {
	if secret == "" || signature == "" {
		return false
	}

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	expected := hex.EncodeToString(mac.Sum(nil))

	return hmac.Equal([]byte(expected), []byte(strings.TrimSpace(signature)))
}

var ErrWebhookTimestampMissing = errors.New("webhook timestamp is missing")

// WebhookTimestampIsFresh enforces the 300 second replay window against the
// SIGNED timestamp field in the body. The unsigned X-Timestamp header is
// deliberately ignored: a captured request could otherwise be replayed with a
// freshened header.
func WebhookTimestampIsFresh(timestamp int64, now int64) error {
	if timestamp <= 0 {
		return ErrWebhookTimestampMissing
	}

	difference := now - timestamp
	if difference < 0 {
		difference = -difference
	}

	if difference > 300 {
		return errors.New("webhook timestamp is outside the 300s window")
	}

	return nil
}

// MaskDocumentNumber keeps at most the last four characters of an identity
// document number.
func MaskDocumentNumber(number string) string {
	trimmed := strings.TrimSpace(number)
	if trimmed == "" {
		return ""
	}

	if len(trimmed) <= 4 {
		return trimmed
	}

	return trimmed[len(trimmed)-4:]
}
