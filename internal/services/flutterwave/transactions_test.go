package flutterwave

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseMajorAmountMinor(t *testing.T) {
	valid := map[string]int64{
		"0":                    0,
		"0.00":                 0,
		"1":                    100,
		"1.5":                  150,
		"1.50":                 150,
		"100.5":                10050,
		"100.50":               10050,
		"0.01":                 1,
		" 12.34 ":              1234,
		"00010.05":             1005,
		"92233720368547758.07": 9223372036854775807,
	}
	for input, want := range valid {
		got, err := ParseMajorAmountMinor(input)
		if err != nil {
			t.Fatalf("ParseMajorAmountMinor(%q) error: %v", input, err)
		}
		if got != want {
			t.Fatalf("ParseMajorAmountMinor(%q) = %d, want %d", input, got, want)
		}
	}

	invalid := []string{
		"", " ", "-1", "+1", "1.234", "1.", ".5", "1e2", "abc",
		"1.2.3", "NaN", "1,00", "92233720368547758.08",
		"9999999999999999999999999999",
	}
	for _, input := range invalid {
		if _, err := ParseMajorAmountMinor(input); err == nil {
			t.Fatalf("ParseMajorAmountMinor(%q) unexpectedly succeeded", input)
		}
	}
}

func TestMajorAmountUnmarshal(t *testing.T) {
	cases := map[string]int64{
		`100`:      10000,
		`100.5`:    10050,
		`"100.50"`: 10050,
	}
	for raw, want := range cases {
		var amount MajorAmount
		if err := amount.UnmarshalJSON([]byte(raw)); err != nil {
			t.Fatalf("UnmarshalJSON(%s): %v", raw, err)
		}
		if !amount.Valid || amount.Minor != want {
			t.Fatalf("UnmarshalJSON(%s) = %+v, want %d", raw, amount, want)
		}
	}

	for _, raw := range []string{`null`, `true`, `{}`, `[]`, `"-1"`, `"1.234"`, `""`} {
		var amount MajorAmount
		if err := amount.UnmarshalJSON([]byte(raw)); err == nil {
			t.Fatalf("UnmarshalJSON(%s) unexpectedly succeeded", raw)
		}
	}
}

func TestVerifyTransactionSuccess(t *testing.T) {
	const secret = "FLWSECK_TEST-supersecret"
	const transactionID = int64(123456)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		if r.URL.Path != "/transactions/123456/verify" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+secret {
			t.Errorf("authorization = %q", got)
		}
		if got := r.Header.Get("Accept"); got != "application/json" {
			t.Errorf("accept = %q", got)
		}

		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{
			"status": "success",
			"message": "Transaction fetched successfully",
			"data": {
				"id": 123456,
				"tx_ref": "top1_ref_1",
				"flw_ref": "FLW-REF-1",
				"status": "successful",
				"currency": "ngn",
				"amount": 100.5,
				"payment_type": "card",
				"created_at": "2026-12-18T10:00:00.000Z"
			}
		}`)
	}))
	defer server.Close()

	client := NewClient(secret, "FLWPUBK_TEST-public", "", "", server.URL)
	verification, err := client.VerifyTransaction(context.Background(), transactionID)
	if err != nil {
		t.Fatalf("VerifyTransaction: %v", err)
	}

	if verification.ID != transactionID {
		t.Fatalf("ID = %d", verification.ID)
	}
	if verification.TxRef != "top1_ref_1" || verification.FlwRef != "FLW-REF-1" {
		t.Fatalf("references = %q / %q", verification.TxRef, verification.FlwRef)
	}
	if verification.Status != "successful" || verification.Currency != "NGN" {
		t.Fatalf("status/currency = %q / %q", verification.Status, verification.Currency)
	}
	if verification.AmountMinor != 10050 {
		t.Fatalf("AmountMinor = %d, want 10050", verification.AmountMinor)
	}
	if verification.PaymentType != "card" {
		t.Fatalf("PaymentType = %q", verification.PaymentType)
	}
}

func TestVerifyTransactionQuotedAmount(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{
			"status": "success",
			"data": {
				"id": 7,
				"tx_ref": "ref_7",
				"status": "successful",
				"currency": "USD",
				"amount": "19.99"
			}
		}`)
	}))
	defer server.Close()

	client := NewClient("secret", "", "", "", server.URL)
	verification, err := client.VerifyTransaction(context.Background(), 7)
	if err != nil {
		t.Fatalf("VerifyTransaction: %v", err)
	}
	if verification.AmountMinor != 1999 || verification.Currency != "USD" {
		t.Fatalf("verification = %+v", verification)
	}
}

func TestVerifyTransactionNotConfiguredAndInvalidID(t *testing.T) {
	client := NewClient("", "", "", "", "")
	if _, err := client.VerifyTransaction(context.Background(), 1); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("unconfigured error = %v", err)
	}

	configured := NewClient("secret", "", "", "", "http://127.0.0.1:1")
	for _, id := range []int64{0, -1} {
		if _, err := configured.VerifyTransaction(context.Background(), id); !errors.Is(err, ErrInvalidResponse) {
			t.Fatalf("invalid id %d error = %v", id, err)
		}
	}
}

func TestVerifyTransactionHTTPErrorMapping(t *testing.T) {
	const secret = "FLWSECK_TEST-supersecret"

	cases := []struct {
		name       string
		statusCode int
		body       string
		wantErr    error
		wantAPIErr bool
	}{
		{
			name:       "unauthorized redacts echoed secret",
			statusCode: http.StatusUnauthorized,
			body:       `{"status":"error","message":"invalid key ` + secret + `","code":"AUTH"}`,
			wantErr:    ErrUnauthorized,
		},
		{
			name:       "forbidden",
			statusCode: http.StatusForbidden,
			body:       `{"status":"error","message":"forbidden"}`,
			wantErr:    ErrUnauthorized,
		},
		{
			name:       "not found",
			statusCode: http.StatusNotFound,
			body:       `{"status":"error","message":"not found"}`,
			wantErr:    ErrNotFound,
		},
		{
			name:       "rate limited",
			statusCode: http.StatusTooManyRequests,
			body:       `{"status":"error","message":"slow down"}`,
			wantErr:    ErrRateLimited,
		},
		{
			name:       "provider unavailable",
			statusCode: http.StatusBadGateway,
			body:       `<html>bad gateway</html>`,
			wantErr:    ErrProviderUnavailable,
		},
		{
			name:       "other API error",
			statusCode: http.StatusBadRequest,
			body:       `{"status":"error","message":"bad request","code":"INVALID"}`,
			wantAPIErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.statusCode)
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()

			client := NewClient(secret, "", "", "", server.URL)
			_, err := client.VerifyTransaction(context.Background(), 42)
			if err == nil {
				t.Fatal("expected an error")
			}
			if tc.wantAPIErr {
				var apiErr *APIError
				if !errors.As(err, &apiErr) || apiErr.StatusCode != tc.statusCode {
					t.Fatalf("error = %v, want APIError %d", err, tc.statusCode)
				}
			} else if !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("error leaked secret: %v", err)
			}
		})
	}
}

func TestVerifyTransactionInvalidResponses(t *testing.T) {
	cases := map[string]string{
		"invalid json":      `not-json`,
		"error envelope":    `{"status":"error","message":"nope"}`,
		"missing data":      `{"status":"success"}`,
		"id mismatch":       `{"status":"success","data":{"id":999,"tx_ref":"ref","status":"successful","currency":"NGN","amount":10}}`,
		"missing tx_ref":    `{"status":"success","data":{"id":42,"status":"successful","currency":"NGN","amount":10}}`,
		"invalid currency":  `{"status":"success","data":{"id":42,"tx_ref":"ref","status":"successful","currency":"N","amount":10}}`,
		"missing status":    `{"status":"success","data":{"id":42,"tx_ref":"ref","currency":"NGN","amount":10}}`,
		"missing amount":    `{"status":"success","data":{"id":42,"tx_ref":"ref","status":"successful","currency":"NGN"}}`,
		"zero amount":       `{"status":"success","data":{"id":42,"tx_ref":"ref","status":"successful","currency":"NGN","amount":0}}`,
		"too many decimals": `{"status":"success","data":{"id":42,"tx_ref":"ref","status":"successful","currency":"NGN","amount":1.234}}`,
		"string amount bad": `{"status":"success","data":{"id":42,"tx_ref":"ref","status":"successful","currency":"NGN","amount":"abc"}}`,
		"non-object data":   `{"status":"success","data":[]}`,
	}

	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, body)
			}))
			defer server.Close()

			client := NewClient("secret", "", "", "", server.URL)
			_, err := client.VerifyTransaction(context.Background(), 42)
			if !errors.Is(err, ErrInvalidResponse) {
				t.Fatalf("error = %v, want ErrInvalidResponse", err)
			}
		})
	}
}
