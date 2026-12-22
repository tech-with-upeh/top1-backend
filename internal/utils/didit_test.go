package utils

import (
	"strings"
	"testing"
)

func TestCanonicalJSONMatchesJavaScriptStringify(t *testing.T) {
	raw := []byte(`{
		"z": 1.0,
		"a": {"b": 2.50, "a": [3.0, 1.5]},
		"event_id": "x",
		"text": "<b>&\u2028"
	}`)

	canonical, err := CanonicalJSON(raw)
	if err != nil {
		t.Fatalf("canonical json: %v", err)
	}

	// Generated with JavaScript using the documented canonicalisation:
	// JSON.stringify(sortKeys(shortenFloats(payload))).
	expected := "{\"a\":{\"a\":[3,1.5],\"b\":2.5},\"event_id\":\"x\",\"text\":\"<b>&\u2028\",\"z\":1}"

	if string(canonical) != expected {
		t.Fatalf("unexpected canonical json:\n got: %s\nwant: %s", canonical, expected)
	}
}

func TestCanonicalJSONPreservesArrayOrder(t *testing.T) {
	canonical, err := CanonicalJSON([]byte(`{"b":1.0,"a":[2.0,0.5],"s":"héllo <tag> & more","n":-0.0}`))
	if err != nil {
		t.Fatalf("canonical json: %v", err)
	}

	expected := `{"a":[2,0.5],"b":1,"n":0,"s":"héllo <tag> & more"}`
	if string(canonical) != expected {
		t.Fatalf("unexpected canonical json:\n got: %s\nwant: %s", canonical, expected)
	}
}

func TestCanonicalJSONRejectsInvalidBody(t *testing.T) {
	if _, err := CanonicalJSON([]byte(`{"a":`)); err == nil {
		t.Fatal("expected an error for truncated json")
	}
}

func TestVerifyDiditSignature(t *testing.T) {
	body := []byte(`{"a":{"a":[3,1.5],"b":2.5},"event_id":"x","text":"<b>&` + "\u2028" + `","z":1}`)

	signature := "e6691977dcdb5513ea0533744f886ef52c3372a07d7074c455a5d60c70a48370"

	if !VerifyDiditSignature("testsecret", body, signature) {
		t.Fatal("expected signature to verify")
	}

	if VerifyDiditSignature("testsecret", body, "deadbeef") {
		t.Fatal("expected a mismatched signature to fail")
	}

	if VerifyDiditSignature("", body, signature) {
		t.Fatal("expected an empty secret to fail")
	}
}

func TestWebhookTimestampIsFresh(t *testing.T) {
	now := int64(1_800_000_000)

	if err := WebhookTimestampIsFresh(now-10, now); err != nil {
		t.Fatalf("fresh timestamp rejected: %v", err)
	}

	if err := WebhookTimestampIsFresh(now-301, now); err == nil {
		t.Fatal("expected an old timestamp to be rejected")
	}

	if err := WebhookTimestampIsFresh(0, now); err == nil {
		t.Fatal("expected a missing timestamp to be rejected")
	}
}

func TestMaskDocumentNumber(t *testing.T) {
	cases := map[string]string{
		"":             "",
		"12":           "12",
		"A123456789":   "6789",
		"  A12345678 ": "5678",
	}

	for input, expected := range cases {
		if got := MaskDocumentNumber(input); got != expected {
			t.Fatalf("MaskDocumentNumber(%q) = %q, want %q", input, got, expected)
		}
	}
}

func TestCanonicalJSONHandlesUnicodeKeys(t *testing.T) {
	canonical, err := CanonicalJSON([]byte(`{"é":"ü","a":"b"}`))
	if err != nil {
		t.Fatalf("canonical json: %v", err)
	}

	if !strings.HasPrefix(string(canonical), `{"a":"b"`) {
		t.Fatalf("keys are not sorted bytewise: %s", canonical)
	}
}
