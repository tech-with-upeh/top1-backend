package flutterwave

import (
	"net/http"
	"testing"
)

func TestNewClientDefaultsAndState(t *testing.T) {
	client := NewClient(" FLWSECK_TEST-secret ", "FLWPUBK_TEST-public", "enc", "hash", "")

	if !client.Enabled() {
		t.Fatal("client with secret key should be enabled")
	}
	if !client.WebhookConfigured() {
		t.Fatal("client with webhook hash should be webhook configured")
	}
	if client.baseURL != DefaultBaseURL {
		t.Fatalf("baseURL = %q, want %q", client.baseURL, DefaultBaseURL)
	}
	if client.secretKey != "FLWSECK_TEST-secret" {
		t.Fatalf("secret key was not trimmed: %q", client.secretKey)
	}
	if client.httpClient == nil {
		t.Fatal("http client was not initialized")
	}

	empty := NewClient("", "", "", "", "")
	if empty.Enabled() {
		t.Fatal("client without secret key should not be enabled")
	}
	if empty.WebhookConfigured() {
		t.Fatal("client without webhook hash should not be webhook configured")
	}
}

func TestVerifyWebhookHash(t *testing.T) {
	client := NewClient("secret", "", "", "shared-webhook-hash", "")

	if !client.VerifyWebhookHash("shared-webhook-hash") {
		t.Fatal("matching verif-hash should verify")
	}
	if !client.VerifyWebhookHash("  shared-webhook-hash  ") {
		t.Fatal("surrounding whitespace should be ignored")
	}
	for _, value := range []string{"", "wrong", "shared-webhook-hash-extra"} {
		if client.VerifyWebhookHash(value) {
			t.Fatalf("VerifyWebhookHash(%q) unexpectedly succeeded", value)
		}
	}

	unconfigured := NewClient("secret", "", "", "", "")
	if unconfigured.VerifyWebhookHash("anything") {
		t.Fatal("unconfigured webhook hash should never verify")
	}

	customHTTP := &http.Client{}
	withHTTP := NewClient("secret", "", "", "hash", "https://example.test/v3/", WithHTTPClient(customHTTP))
	if withHTTP.httpClient != customHTTP {
		t.Fatal("WithHTTPClient did not replace HTTP client")
	}
	if withHTTP.baseURL != "https://example.test/v3" {
		t.Fatalf("baseURL = %q", withHTTP.baseURL)
	}
}
