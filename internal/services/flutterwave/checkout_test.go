package flutterwave

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func validInitializeCheckoutInput() InitializeCheckoutInput {
	return InitializeCheckoutInput{
		TxRef:          "top1-topup-test",
		AmountMinor:    125075,
		Currency:       "ngn",
		RedirectURL:    "http://localhost:3000/wallet/topup/complete",
		CustomerEmail:  "ada@example.com",
		CustomerName:   "Ada Lovelace",
		CustomerPhone:  "+2348012345678",
		Title:          "Top1 wallet top-up",
		Description:    "Fund your Top1 wallet",
		PaymentOptions: DefaultCheckoutPaymentOptions,
		Meta: map[string]any{
			"payment_intent_id": "intent-1",
		},
	}
}

func TestFormatCheckoutAmount(t *testing.T) {
	cases := map[int64]string{
		1:                   "0.01",
		10:                  "0.10",
		99:                  "0.99",
		100:                 "1",
		10050:               "100.50",
		125075:              "1250.75",
		9223372036854775807: "92233720368547758.07",
	}
	for minor, want := range cases {
		got, err := formatCheckoutAmount(minor)
		if err != nil {
			t.Fatalf("formatCheckoutAmount(%d): %v", minor, err)
		}
		if got != want {
			t.Fatalf("formatCheckoutAmount(%d) = %q, want %q", minor, got, want)
		}
	}
	for _, minor := range []int64{0, -1} {
		if _, err := formatCheckoutAmount(minor); !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("formatCheckoutAmount(%d) error = %v, want ErrInvalidRequest", minor, err)
		}
	}
}

func TestInitializeCheckoutSuccess(t *testing.T) {
	const secret = "FLWSECK_TEST-supersecret"
	var captured map[string]any

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/payments" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+secret {
			t.Errorf("authorization = %q", got)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("content-type = %q", got)
		}
		if got := r.Header.Get("Accept"); got != "application/json" {
			t.Errorf("accept = %q", got)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		decoder := json.NewDecoder(strings.NewReader(string(body)))
		decoder.UseNumber()
		if err := decoder.Decode(&captured); err != nil {
			t.Errorf("decode request body: %v (body=%s)", err, body)
		}

		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{
			"status": "success",
			"message": "Hosted Link",
			"data": {
				"link": "https://checkout.flutterwave.com/v3/hosted/pay/abc123"
			}
		}`)
	}))
	defer server.Close()

	client := NewClient(secret, "", "", "", server.URL)
	session, err := client.InitializeCheckout(
		context.Background(),
		validInitializeCheckoutInput(),
	)
	if err != nil {
		t.Fatalf("InitializeCheckout: %v", err)
	}
	if session.Link != "https://checkout.flutterwave.com/v3/hosted/pay/abc123" ||
		session.Message != "Hosted Link" {
		t.Fatalf("session = %+v", session)
	}

	if captured["tx_ref"] != "top1-topup-test" ||
		captured["currency"] != "NGN" ||
		captured["redirect_url"] != "http://localhost:3000/wallet/topup/complete" ||
		captured["payment_options"] != DefaultCheckoutPaymentOptions {
		t.Fatalf("request body = %#v", captured)
	}
	if amount, ok := captured["amount"].(json.Number); !ok || amount.String() != "1250.75" {
		t.Fatalf("amount = %#v, want exact JSON number 1250.75", captured["amount"])
	}

	customer, ok := captured["customer"].(map[string]any)
	if !ok ||
		customer["email"] != "ada@example.com" ||
		customer["name"] != "Ada Lovelace" ||
		customer["phonenumber"] != "+2348012345678" {
		t.Fatalf("customer = %#v", captured["customer"])
	}
	customizations, ok := captured["customizations"].(map[string]any)
	if !ok ||
		customizations["title"] != "Top1 wallet top-up" ||
		customizations["description"] != "Fund your Top1 wallet" {
		t.Fatalf("customizations = %#v", captured["customizations"])
	}
	meta, ok := captured["meta"].(map[string]any)
	if !ok || meta["payment_intent_id"] != "intent-1" {
		t.Fatalf("meta = %#v", captured["meta"])
	}
}

func TestInitializeCheckoutWholeAmountAndOptionalFields(t *testing.T) {
	input := validInitializeCheckoutInput()
	input.AmountMinor = 10000
	input.CustomerName = ""
	input.CustomerPhone = ""
	input.Title = ""
	input.Description = ""
	input.PaymentOptions = ""
	input.Meta = nil

	var raw map[string]json.RawMessage
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &raw); err != nil {
			t.Errorf("decode request: %v", err)
		}
		fmt.Fprint(w, `{"status":"success","data":{"link":"https://checkout.flutterwave.com/pay/1"}}`)
	}))
	defer server.Close()

	client := NewClient("secret", "", "", "", server.URL)
	if _, err := client.InitializeCheckout(context.Background(), input); err != nil {
		t.Fatalf("InitializeCheckout: %v", err)
	}
	if got := string(raw["amount"]); got != "100" {
		t.Fatalf("amount raw = %q, want 100", got)
	}
	for _, omitted := range []string{"payment_options", "customizations", "meta"} {
		if _, exists := raw[omitted]; exists {
			t.Fatalf("expected %s to be omitted: %s", omitted, raw[omitted])
		}
	}
	var customer map[string]json.RawMessage
	if err := json.Unmarshal(raw["customer"], &customer); err != nil {
		t.Fatalf("decode customer: %v", err)
	}
	if _, exists := customer["name"]; exists {
		t.Fatalf("empty name was not omitted: %s", customer["name"])
	}
	if _, exists := customer["phonenumber"]; exists {
		t.Fatalf("empty phone was not omitted: %s", customer["phonenumber"])
	}
}

func TestInitializeCheckoutValidation(t *testing.T) {
	if _, err := NewClient("", "", "", "", "").InitializeCheckout(
		context.Background(),
		validInitializeCheckoutInput(),
	); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("unconfigured error = %v, want ErrNotConfigured", err)
	}

	cases := map[string]func(*InitializeCheckoutInput){
		"missing tx_ref":        func(in *InitializeCheckoutInput) { in.TxRef = " " },
		"long tx_ref":           func(in *InitializeCheckoutInput) { in.TxRef = strings.Repeat("a", 129) },
		"zero amount":           func(in *InitializeCheckoutInput) { in.AmountMinor = 0 },
		"negative amount":       func(in *InitializeCheckoutInput) { in.AmountMinor = -1 },
		"missing currency":      func(in *InitializeCheckoutInput) { in.Currency = "" },
		"short currency":        func(in *InitializeCheckoutInput) { in.Currency = "NG" },
		"non-letter currency":   func(in *InitializeCheckoutInput) { in.Currency = "N1N" },
		"missing redirect":      func(in *InitializeCheckoutInput) { in.RedirectURL = "" },
		"bad redirect scheme":   func(in *InitializeCheckoutInput) { in.RedirectURL = "javascript:alert(1)" },
		"redirect without host": func(in *InitializeCheckoutInput) { in.RedirectURL = "https:///path" },
		"long redirect":         func(in *InitializeCheckoutInput) { in.RedirectURL = "https://example.com/" + strings.Repeat("a", 2100) },
		"missing email":         func(in *InitializeCheckoutInput) { in.CustomerEmail = "" },
		"invalid email":         func(in *InitializeCheckoutInput) { in.CustomerEmail = "not-an-email" },
		"long email":            func(in *InitializeCheckoutInput) { in.CustomerEmail = strings.Repeat("a", 250) + "@x.com" },
		"long name":             func(in *InitializeCheckoutInput) { in.CustomerName = strings.Repeat("a", 129) },
		"long phone":            func(in *InitializeCheckoutInput) { in.CustomerPhone = strings.Repeat("1", 33) },
		"long title":            func(in *InitializeCheckoutInput) { in.Title = strings.Repeat("a", 129) },
		"long description":      func(in *InitializeCheckoutInput) { in.Description = strings.Repeat("a", 257) },
		"long options":          func(in *InitializeCheckoutInput) { in.PaymentOptions = strings.Repeat("a", 129) },
	}

	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	client := NewClient("secret", "", "", "", server.URL)

	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			input := validInitializeCheckoutInput()
			mutate(&input)
			_, err := client.InitializeCheckout(context.Background(), input)
			if !errors.Is(err, ErrInvalidRequest) {
				t.Fatalf("error = %v, want ErrInvalidRequest", err)
			}
		})
	}
	if requests != 0 {
		t.Fatalf("invalid checkout requests reached provider %d times", requests)
	}
}

func TestInitializeCheckoutHTTPErrorMapping(t *testing.T) {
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
			body:       `{"status":"error","message":"invalid key ` + secret + `"}`,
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
			name:       "bad request API error",
			statusCode: http.StatusBadRequest,
			body:       `{"status":"error","message":"invalid amount","code":"INVALID"}`,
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
			_, err := client.InitializeCheckout(
				context.Background(),
				validInitializeCheckoutInput(),
			)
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

func TestInitializeCheckoutInvalidResponses(t *testing.T) {
	cases := map[string]string{
		"not json":         `not-json`,
		"error envelope":   `{"status":"error","message":"no","data":{"link":"https://checkout.flutterwave.com/x"}}`,
		"missing data":     `{"status":"success"}`,
		"null data":        `{"status":"success","data":null}`,
		"array data":       `{"status":"success","data":[]}`,
		"missing link":     `{"status":"success","data":{"foo":"bar"}}`,
		"empty link":       `{"status":"success","data":{"link":"  "}}`,
		"non-string link":  `{"status":"success","data":{"link":123}}`,
		"http link":        `{"status":"success","data":{"link":"http://checkout.flutterwave.com/x"}}`,
		"non-https scheme": `{"status":"success","data":{"link":"javascript:alert(1)"}}`,
		"relative link":    `{"status":"success","data":{"link":"/hosted/pay"}}`,
		"long link":        `{"status":"success","data":{"link":"https://checkout.flutterwave.com/` + strings.Repeat("a", 2048) + `"}}`,
	}

	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, body)
			}))
			defer server.Close()

			client := NewClient("secret", "", "", "", server.URL)
			_, err := client.InitializeCheckout(
				context.Background(),
				validInitializeCheckoutInput(),
			)
			if !errors.Is(err, ErrInvalidResponse) {
				t.Fatalf("error = %v, want ErrInvalidResponse", err)
			}
		})
	}
}
