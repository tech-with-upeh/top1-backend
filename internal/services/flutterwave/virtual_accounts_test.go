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

func validStaticVirtualAccountInput() CreateStaticVirtualAccountInput {
	return CreateStaticVirtualAccountInput{
		Email:       "ada@example.com",
		FirstName:   "Ada",
		LastName:    "Lovelace",
		PhoneNumber: "+2348012345678",
		Narration:   "Top1 wallet funding",
		TxRef:       "top1-va-test",
		BVN:         "12345678901",
	}
}

func TestCreateStaticVirtualAccountSuccess(t *testing.T) {
	const secret = "FLWSECK_TEST-supersecret"
	const bvn = "12345678901"
	input := validStaticVirtualAccountInput()

	var captured map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/virtual-account-numbers" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+secret {
			t.Errorf("authorization = %q", got)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("content-type = %q", got)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		if err := json.Unmarshal(body, &captured); err != nil {
			t.Errorf("decode request body: %v (body=%s)", err, body)
		}

		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{
			"status": "success",
			"message": "Virtual account created",
			"data": {
				"response_code": "02",
				"response_message": "Account created successfully",
				"flw_ref": "FLW-VA-1",
				"order_ref": "ORD-VA-1",
				"account_number": "0123456789",
				"frequency": "N/A",
				"bank_name": "WEMA BANK",
				"created_at": "2026-12-18T10:00:00.000Z",
				"expiry_date": "N/A",
				"note": "Permanent account",
				"amount": null,
				"currency": "NGN"
			}
		}`)
	}))
	defer server.Close()

	client := NewClient(secret, "", "", "", server.URL)
	account, err := client.CreateStaticVirtualAccount(context.Background(), input)
	if err != nil {
		t.Fatalf("CreateStaticVirtualAccount: %v", err)
	}

	if captured["email"] != input.Email ||
		captured["currency"] != "NGN" ||
		captured["is_permanent"] != true ||
		captured["tx_ref"] != input.TxRef ||
		captured["firstname"] != input.FirstName ||
		captured["lastname"] != input.LastName ||
		captured["phonenumber"] != input.PhoneNumber ||
		captured["narration"] != input.Narration ||
		captured["bvn"] != bvn {
		t.Fatalf("request body = %#v", captured)
	}
	if _, exists := captured["nin"]; exists {
		t.Fatalf("request body unexpectedly included nin: %#v", captured)
	}
	if _, exists := captured["amount"]; exists {
		t.Fatalf("static account request unexpectedly included amount: %#v", captured)
	}

	if account.AccountNumber != "0123456789" ||
		account.BankName != "WEMA BANK" ||
		account.OrderRef != "ORD-VA-1" ||
		account.FLWRef != "FLW-VA-1" ||
		account.ResponseCode != "02" ||
		account.ResponseMessage != "Account created successfully" {
		t.Fatalf("account = %+v", account)
	}
}

func TestCreateStaticVirtualAccountNIN(t *testing.T) {
	input := validStaticVirtualAccountInput()
	input.BVN = ""
	input.NIN = " 98765432109 "
	input.PhoneNumber = ""
	input.Narration = ""

	var captured map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		fmt.Fprint(w, `{
			"status": "success",
			"data": {
				"flw_ref": "",
				"order_ref": "ORD-2",
				"account_number": "9876543210",
				"bank_name": "PROVIDUS BANK",
				"currency": "NGN"
			}
		}`)
	}))
	defer server.Close()

	client := NewClient("secret", "", "", "", server.URL)
	account, err := client.CreateStaticVirtualAccount(context.Background(), input)
	if err != nil {
		t.Fatalf("CreateStaticVirtualAccount: %v", err)
	}
	if captured["nin"] != "98765432109" {
		t.Fatalf("nin = %#v", captured["nin"])
	}
	if _, exists := captured["bvn"]; exists {
		t.Fatalf("request body unexpectedly included bvn: %#v", captured)
	}
	if _, exists := captured["phonenumber"]; exists {
		t.Fatalf("empty phonenumber was not omitted: %#v", captured)
	}
	if _, exists := captured["narration"]; exists {
		t.Fatalf("empty narration was not omitted: %#v", captured)
	}
	if account.AccountNumber != "9876543210" || account.BankName != "PROVIDUS BANK" || account.OrderRef != "ORD-2" {
		t.Fatalf("account = %+v", account)
	}
	if account.FLWRef != "" {
		t.Fatalf("FLWRef = %q, want empty", account.FLWRef)
	}
}

func TestCreateStaticVirtualAccountValidation(t *testing.T) {
	if _, err := NewClient("", "", "", "", "").CreateStaticVirtualAccount(
		context.Background(),
		validStaticVirtualAccountInput(),
	); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("unconfigured error = %v, want ErrNotConfigured", err)
	}

	cases := map[string]func(*CreateStaticVirtualAccountInput){
		"missing email":     func(in *CreateStaticVirtualAccountInput) { in.Email = " " },
		"long email":        func(in *CreateStaticVirtualAccountInput) { in.Email = strings.Repeat("a", 250) + "@x.io" },
		"missing firstname": func(in *CreateStaticVirtualAccountInput) { in.FirstName = "" },
		"long firstname":    func(in *CreateStaticVirtualAccountInput) { in.FirstName = strings.Repeat("a", 51) },
		"missing lastname":  func(in *CreateStaticVirtualAccountInput) { in.LastName = "" },
		"long lastname":     func(in *CreateStaticVirtualAccountInput) { in.LastName = strings.Repeat("a", 51) },
		"long phone":        func(in *CreateStaticVirtualAccountInput) { in.PhoneNumber = strings.Repeat("1", 31) },
		"long narration":    func(in *CreateStaticVirtualAccountInput) { in.Narration = strings.Repeat("a", 129) },
		"missing tx_ref":    func(in *CreateStaticVirtualAccountInput) { in.TxRef = "" },
		"long tx_ref":       func(in *CreateStaticVirtualAccountInput) { in.TxRef = strings.Repeat("a", 129) },
		"neither identity":  func(in *CreateStaticVirtualAccountInput) { in.BVN = "" },
		"both identities":   func(in *CreateStaticVirtualAccountInput) { in.NIN = "98765432109" },
		"long bvn":          func(in *CreateStaticVirtualAccountInput) { in.BVN = strings.Repeat("1", 33) },
		"long nin":          func(in *CreateStaticVirtualAccountInput) { in.NIN = strings.Repeat("1", 33) },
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
			input := validStaticVirtualAccountInput()
			mutate(&input)
			_, err := client.CreateStaticVirtualAccount(context.Background(), input)
			if !errors.Is(err, ErrInvalidRequest) {
				t.Fatalf("error = %v, want ErrInvalidRequest", err)
			}
		})
	}
	if requests != 0 {
		t.Fatalf("invalid requests reached provider %d times", requests)
	}
}

func TestCreateStaticVirtualAccountHTTPErrorMapping(t *testing.T) {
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
			body:       `{"status":"error","message":"invalid BVN","code":"INVALID"}`,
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
			_, err := client.CreateStaticVirtualAccount(
				context.Background(),
				validStaticVirtualAccountInput(),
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

func TestCreateStaticVirtualAccountInvalidResponses(t *testing.T) {
	cases := map[string]string{
		"not json":             `not-json`,
		"error envelope":       `{"status":"error","message":"no"}`,
		"missing data":         `{"status":"success"}`,
		"null data":            `{"status":"success","data":null}`,
		"array data":           `{"status":"success","data":[]}`,
		"missing account":      `{"status":"success","data":{"bank_name":"WEMA BANK","order_ref":"ORD","currency":"NGN"}}`,
		"missing bank":         `{"status":"success","data":{"account_number":"0123456789","order_ref":"ORD","currency":"NGN"}}`,
		"missing order ref":    `{"status":"success","data":{"account_number":"0123456789","bank_name":"WEMA BANK","currency":"NGN"}}`,
		"wrong currency":       `{"status":"success","data":{"account_number":"0123456789","bank_name":"WEMA BANK","order_ref":"ORD","currency":"USD"}}`,
		"long account":         `{"status":"success","data":{"account_number":"` + strings.Repeat("1", 65) + `","bank_name":"WEMA BANK","order_ref":"ORD","currency":"NGN"}}`,
		"long bank":            `{"status":"success","data":{"account_number":"0123456789","bank_name":"` + strings.Repeat("b", 129) + `","order_ref":"ORD","currency":"NGN"}}`,
		"long order ref":       `{"status":"success","data":{"account_number":"0123456789","bank_name":"WEMA BANK","order_ref":"` + strings.Repeat("o", 129) + `","currency":"NGN"}}`,
		"long flw ref":         `{"status":"success","data":{"account_number":"0123456789","bank_name":"WEMA BANK","order_ref":"ORD","flw_ref":"` + strings.Repeat("f", 257) + `","currency":"NGN"}}`,
		"bad response message": `{"status":"success","data":{"account_number":"0123456789","bank_name":"WEMA BANK","order_ref":"ORD","response_message":{"bad":true}}}`,
	}

	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, body)
			}))
			defer server.Close()

			client := NewClient("secret", "", "", "", server.URL)
			_, err := client.CreateStaticVirtualAccount(
				context.Background(),
				validStaticVirtualAccountInput(),
			)
			if !errors.Is(err, ErrInvalidResponse) {
				t.Fatalf("error = %v, want ErrInvalidResponse", err)
			}
		})
	}
}
