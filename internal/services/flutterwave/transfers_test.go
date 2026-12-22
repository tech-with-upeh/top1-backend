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

func validInitiateTransferInput() InitiateTransferInput {
	return InitiateTransferInput{
		Reference:     "top1-payout-test",
		AmountMinor:   50075,
		Currency:      "ngn",
		AccountBank:   "044",
		AccountNumber: "0123456789",
		AccountName:   "Ada Lovelace",
		Narration:     "Top1 payout",
	}
}

func TestInitiateTransferSuccess(t *testing.T) {
	const secret = "FLWSECK_TEST-supersecret"
	var captured map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/transfers" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+secret {
			t.Errorf("authorization = %q", got)
		}
		body, _ := io.ReadAll(r.Body)
		decoder := json.NewDecoder(strings.NewReader(string(body)))
		decoder.UseNumber()
		if err := decoder.Decode(&captured); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		fmt.Fprint(w, `{
			"status": "success",
			"message": "Transfer Queued",
			"data": {
				"id": 98765,
				"reference": "top1-payout-test",
				"status": "pending",
				"currency": "NGN",
				"amount": 500.75,
				"fee": 10.5
			}
		}`)
	}))
	defer server.Close()

	client := NewClient(secret, "", "", "", server.URL)
	result, err := client.InitiateTransfer(context.Background(), validInitiateTransferInput())
	if err != nil {
		t.Fatalf("InitiateTransfer: %v", err)
	}
	if result.ID != 98765 ||
		result.Reference != "top1-payout-test" ||
		result.Status != "pending" ||
		result.Currency != "NGN" ||
		result.AmountMinor != 50075 ||
		result.FeeMinor != 1050 {
		t.Fatalf("result = %+v", result)
	}
	if amount, ok := captured["amount"].(json.Number); !ok || amount.String() != "500.75" {
		t.Fatalf("amount = %#v", captured["amount"])
	}
	if captured["account_bank"] != "044" ||
		captured["account_number"] != "0123456789" ||
		captured["currency"] != "NGN" ||
		captured["reference"] != "top1-payout-test" ||
		captured["narration"] != "Top1 payout" ||
		captured["beneficiary_name"] != "Ada Lovelace" {
		t.Fatalf("request body = %#v", captured)
	}
}

func TestVerifyTransferSuccessAndStringID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		if r.URL.Path != "/transfers/12345" {
			t.Errorf("path = %q", r.URL.Path)
		}
		fmt.Fprint(w, `{
			"status": "success",
			"data": {
				"id": "12345",
				"reference": "top1-payout-test",
				"status": "SUCCESSFUL",
				"currency": "ngn",
				"amount": "100.50",
				"fee": null
			}
		}`)
	}))
	defer server.Close()

	client := NewClient("secret", "", "", "", server.URL)
	result, err := client.VerifyTransfer(context.Background(), 12345)
	if err != nil {
		t.Fatalf("VerifyTransfer: %v", err)
	}
	if result.ID != 12345 ||
		result.Status != "successful" ||
		result.Currency != "NGN" ||
		result.AmountMinor != 10050 ||
		result.FeeMinor != 0 {
		t.Fatalf("result = %+v", result)
	}
}

func TestInitiateTransferValidation(t *testing.T) {
	if _, err := NewClient("", "", "", "", "").InitiateTransfer(
		context.Background(),
		validInitiateTransferInput(),
	); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("unconfigured error = %v, want ErrNotConfigured", err)
	}
	if _, err := NewClient("secret", "", "", "", "http://127.0.0.1:1").VerifyTransfer(
		context.Background(),
		0,
	); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("invalid verify id error = %v, want ErrInvalidRequest", err)
	}

	cases := map[string]func(*InitiateTransferInput){
		"missing reference": func(in *InitiateTransferInput) { in.Reference = "" },
		"long reference":    func(in *InitiateTransferInput) { in.Reference = strings.Repeat("a", 129) },
		"zero amount":       func(in *InitiateTransferInput) { in.AmountMinor = 0 },
		"negative amount":   func(in *InitiateTransferInput) { in.AmountMinor = -1 },
		"bad currency":      func(in *InitiateTransferInput) { in.Currency = "NG" },
		"missing bank":      func(in *InitiateTransferInput) { in.AccountBank = "" },
		"long bank":         func(in *InitiateTransferInput) { in.AccountBank = strings.Repeat("a", 65) },
		"short account":     func(in *InitiateTransferInput) { in.AccountNumber = "123" },
		"non-digit account": func(in *InitiateTransferInput) { in.AccountNumber = "01234abcde" },
		"long account":      func(in *InitiateTransferInput) { in.AccountNumber = strings.Repeat("1", 21) },
		"long beneficiary":  func(in *InitiateTransferInput) { in.AccountName = strings.Repeat("a", 129) },
		"missing narration": func(in *InitiateTransferInput) { in.Narration = "" },
		"long narration":    func(in *InitiateTransferInput) { in.Narration = strings.Repeat("a", 257) },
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
			input := validInitiateTransferInput()
			mutate(&input)
			if _, err := client.InitiateTransfer(context.Background(), input); !errors.Is(err, ErrInvalidRequest) {
				t.Fatalf("error = %v, want ErrInvalidRequest", err)
			}
		})
	}
	if requests != 0 {
		t.Fatalf("invalid transfer requests reached provider %d times", requests)
	}
}

func TestTransferHTTPErrorMapping(t *testing.T) {
	const secret = "FLWSECK_TEST-supersecret"
	cases := []struct {
		name       string
		statusCode int
		body       string
		wantErr    error
		wantAPIErr bool
	}{
		{
			name:       "unauthorized redacts secret",
			statusCode: http.StatusUnauthorized,
			body:       `{"status":"error","message":"bad key ` + secret + `"}`,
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
			body:       `<html>bad</html>`,
			wantErr:    ErrProviderUnavailable,
		},
		{
			name:       "api error",
			statusCode: http.StatusBadRequest,
			body:       `{"status":"error","message":"invalid account"}`,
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
			_, err := client.InitiateTransfer(context.Background(), validInitiateTransferInput())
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

func TestTransferInvalidResponses(t *testing.T) {
	cases := map[string]string{
		"not json":       `not-json`,
		"error status":   `{"status":"error","data":{"id":1,"reference":"ref","status":"successful","currency":"NGN"}}`,
		"missing data":   `{"status":"success"}`,
		"bad id":         `{"status":"success","data":{"id":"abc","reference":"ref","status":"successful","currency":"NGN"}}`,
		"zero id":        `{"status":"success","data":{"id":0,"reference":"ref","status":"successful","currency":"NGN"}}`,
		"missing ref":    `{"status":"success","data":{"id":1,"reference":"","status":"successful","currency":"NGN"}}`,
		"missing status": `{"status":"success","data":{"id":1,"reference":"ref","status":"","currency":"NGN"}}`,
		"bad currency":   `{"status":"success","data":{"id":1,"reference":"ref","status":"successful","currency":"N"}}`,
		"negative fee":   `{"status":"success","data":{"id":1,"reference":"ref","status":"successful","currency":"NGN","fee":-1}}`,
		"zero amount":    `{"status":"success","data":{"id":1,"reference":"ref","status":"successful","currency":"NGN","amount":0}}`,
		"mismatched ref": `{"status":"success","data":{"id":1,"reference":"other-ref","status":"successful","currency":"NGN"}}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, body)
			}))
			defer server.Close()
			client := NewClient("secret", "", "", "", server.URL)
			_, err := client.InitiateTransfer(context.Background(), validInitiateTransferInput())
			if !errors.Is(err, ErrInvalidResponse) {
				t.Fatalf("error = %v, want ErrInvalidResponse", err)
			}
		})
	}
}

func TestInitiateTransferUSDDomiciliaryAndInternational(t *testing.T) {
	t.Run("USD domiciliary includes account_bank and meta array", func(t *testing.T) {
		input := validInitiateTransferInput()
		input.Currency = "USD"
		input.AccountBank = "044"
		input.AccountNumber = "0690000031"
		input.AccountName = "Domiciliary User"
		input.Meta = map[string]string{
			"sender":              "Top1",
			"beneficiary_country": "NG",
			"email":               "user@example.com",
		}
		var captured map[string]any
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			decoder := json.NewDecoder(strings.NewReader(string(body)))
			decoder.UseNumber()
			if err := decoder.Decode(&captured); err != nil {
				t.Errorf("decode request: %v", err)
			}
			fmt.Fprint(w, `{"status":"success","data":{"id":101,"reference":"top1-payout-test","status":"NEW","currency":"USD","amount":500.75,"fee":0}}`)
		}))
		defer server.Close()
		client := NewClient("secret", "", "", "", server.URL)
		result, err := client.InitiateTransfer(context.Background(), input)
		if err != nil {
			t.Fatalf("InitiateTransfer USD domiciliary: %v", err)
		}
		if result.Status != "new" || result.Currency != "USD" {
			t.Fatalf("result = %+v", result)
		}
		if captured["account_bank"] != "044" || captured["currency"] != "USD" {
			t.Fatalf("captured = %#v", captured)
		}
		metaRaw, ok := captured["meta"].([]any)
		if !ok || len(metaRaw) != 1 {
			t.Fatalf("meta = %#v, want single-object array", captured["meta"])
		}
		meta, _ := metaRaw[0].(map[string]any)
		if meta["sender"] != "Top1" || meta["beneficiary_country"] != "NG" || meta["email"] != "user@example.com" {
			t.Fatalf("meta = %#v", meta)
		}
	})

	t.Run("USD international omits account_bank and sends required meta", func(t *testing.T) {
		input := validInitiateTransferInput()
		input.Currency = "USD"
		input.AccountBank = ""
		input.AccountNumber = "US12345678"
		input.AccountName = "Mark Cuban"
		input.Meta = map[string]string{
			"routing_number":      "101019644",
			"swift_code":          "IRVTUS3N",
			"bank_name":           "BANK OF AMERICA, N.A., SAN FRANCISCO, CA",
			"account_type":        "CHECKING",
			"beneficiary_address": "San Francisco, 4 Newton",
			"postal_code":         "EC2A",
			"street_number":       "31",
			"street_name":         "Handelsbank Elsenheimer Str.",
		}
		var captured map[string]any
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			decoder := json.NewDecoder(strings.NewReader(string(body)))
			decoder.UseNumber()
			if err := decoder.Decode(&captured); err != nil {
				t.Errorf("decode request: %v", err)
			}
			fmt.Fprint(w, `{"status":"success","data":{"id":102,"reference":"top1-payout-test","status":"NEW","currency":"USD","amount":500.75,"fee":0}}`)
		}))
		defer server.Close()
		client := NewClient("secret", "", "", "", server.URL)
		if _, err := client.InitiateTransfer(context.Background(), input); err != nil {
			t.Fatalf("InitiateTransfer USD international: %v", err)
		}
		if _, exists := captured["account_bank"]; exists {
			t.Fatalf("international USD request unexpectedly included account_bank: %#v", captured["account_bank"])
		}
		if captured["account_number"] != "US12345678" || captured["beneficiary_name"] != "Mark Cuban" {
			t.Fatalf("captured = %#v", captured)
		}
		metaRaw, ok := captured["meta"].([]any)
		if !ok || len(metaRaw) != 1 {
			t.Fatalf("meta = %#v", captured["meta"])
		}
		meta, _ := metaRaw[0].(map[string]any)
		if meta["routing_number"] != "101019644" ||
			meta["swift_code"] != "IRVTUS3N" ||
			meta["account_type"] != "checking" {
			t.Fatalf("meta = %#v", meta)
		}
	})
}

func TestInitiateTransferUSDValidation(t *testing.T) {
	base := validInitiateTransferInput()
	base.Currency = "USD"
	base.AccountBank = ""
	base.AccountNumber = "US12345678"
	base.AccountName = "Mark Cuban"
	validMeta := func() map[string]string {
		return map[string]string{
			"routing_number":      "101019644",
			"swift_code":          "IRVTUS3N",
			"bank_name":           "BANK OF AMERICA",
			"account_type":        "checking",
			"beneficiary_address": "San Francisco",
			"postal_code":         "94105",
			"street_number":       "31",
			"street_name":         "Main St",
		}
	}

	cases := map[string]func(*InitiateTransferInput){
		"missing beneficiary name": func(in *InitiateTransferInput) {
			in.AccountName = ""
			in.Meta = validMeta()
		},
		"missing meta": func(in *InitiateTransferInput) {
			in.Meta = nil
		},
		"missing routing": func(in *InitiateTransferInput) {
			meta := validMeta()
			delete(meta, "routing_number")
			in.Meta = meta
		},
		"missing swift": func(in *InitiateTransferInput) {
			meta := validMeta()
			delete(meta, "swift_code")
			in.Meta = meta
		},
		"missing bank name": func(in *InitiateTransferInput) {
			meta := validMeta()
			delete(meta, "bank_name")
			in.Meta = meta
		},
		"bad account type": func(in *InitiateTransferInput) {
			meta := validMeta()
			meta["account_type"] = "savings"
			in.Meta = meta
		},
		"missing address": func(in *InitiateTransferInput) {
			meta := validMeta()
			delete(meta, "beneficiary_address")
			in.Meta = meta
		},
		"bad meta key": func(in *InitiateTransferInput) {
			meta := validMeta()
			meta["bad key"] = "value"
			in.Meta = meta
		},
		"empty meta value": func(in *InitiateTransferInput) {
			meta := validMeta()
			meta["email"] = ""
			in.Meta = meta
		},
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
			input := base
			input.Meta = validMeta()
			mutate(&input)
			if _, err := client.InitiateTransfer(context.Background(), input); !errors.Is(err, ErrInvalidRequest) {
				t.Fatalf("error = %v, want ErrInvalidRequest", err)
			}
		})
	}
	if requests != 0 {
		t.Fatalf("invalid USD transfer requests reached provider %d times", requests)
	}
}

func TestVerifyTransferFractionalResponses(t *testing.T) {
	cases := []struct {
		name        string
		body        string
		wantAmount  int64
		wantFee     int64
		wantInvalid bool
	}{
		{
			name:       "three decimal fee rounds half up",
			body:       `{"status":"success","data":{"id":42,"reference":"ref","status":"successful","currency":"USD","amount":5.000,"fee":40.325}}`,
			wantAmount: 500,
			wantFee:    4033,
		},
		{
			name:       "fee just below half rounds down",
			body:       `{"status":"success","data":{"id":42,"reference":"ref","status":"successful","currency":"USD","amount":500,"fee":40.324}}`,
			wantAmount: 50000,
			wantFee:    4032,
		},
		{
			name:       "quoted fee with trailing zeros",
			body:       `{"status":"success","data":{"id":42,"reference":"ref","status":"successful","currency":"USD","amount":"5.00","fee":"2.500"}}`,
			wantAmount: 500,
			wantFee:    250,
		},
		{
			name:       "null fee is zero",
			body:       `{"status":"success","data":{"id":42,"reference":"ref","status":"successful","currency":"USD","amount":5,"fee":null}}`,
			wantAmount: 500,
			wantFee:    0,
		},
		{
			name:        "amount with sub-minor fraction is rejected",
			body:        `{"status":"success","data":{"id":42,"reference":"ref","status":"successful","currency":"USD","amount":5.004,"fee":0}}`,
			wantInvalid: true,
		},
		{
			name:        "negative fee is rejected",
			body:        `{"status":"success","data":{"id":42,"reference":"ref","status":"successful","currency":"USD","amount":5,"fee":-1}}`,
			wantInvalid: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			client := NewClient("secret", "", "", "", server.URL)
			result, err := client.VerifyTransfer(context.Background(), 42)
			if tc.wantInvalid {
				if !errors.Is(err, ErrInvalidResponse) {
					t.Fatalf("error = %v, want ErrInvalidResponse", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("VerifyTransfer: %v", err)
			}
			if result.AmountMinor != tc.wantAmount || result.FeeMinor != tc.wantFee {
				t.Fatalf("result = %+v, want amount %d fee %d", result, tc.wantAmount, tc.wantFee)
			}
		})
	}
}
