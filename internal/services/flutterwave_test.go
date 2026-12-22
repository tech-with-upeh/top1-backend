package services

import (
	"context"
	"errors"
	"strings"
	"testing"

	"top1/internal/models"
	"top1/internal/services/flutterwave"
)

func TestParseFlutterwaveWebhook(t *testing.T) {
	t.Run("supported charge", func(t *testing.T) {
		parsed, err := parseFlutterwaveWebhook([]byte(
			`{"event":"charge.completed","data":{"id":12345,"tx_ref":"top1-ref"}}`,
		))
		if err != nil {
			t.Fatalf("parseFlutterwaveWebhook: %v", err)
		}
		if !parsed.supported || parsed.eventType != models.FlutterwaveEventChargeCompleted {
			t.Fatalf("parsed = %+v", parsed)
		}
		if parsed.transactionID != 12345 || parsed.txRef != "top1-ref" {
			t.Fatalf("parsed = %+v", parsed)
		}
	})

	t.Run("supported charge with trimmed fields", func(t *testing.T) {
		parsed, err := parseFlutterwaveWebhook([]byte(
			`{"event":" charge.completed ","data":{"id":9,"tx_ref":" top1-ref "}}`,
		))
		if err != nil {
			t.Fatalf("parseFlutterwaveWebhook: %v", err)
		}
		if parsed.transactionID != 9 || parsed.txRef != "top1-ref" {
			t.Fatalf("parsed = %+v", parsed)
		}
	})

	t.Run("supported transfer completed event", func(t *testing.T) {
		parsed, err := parseFlutterwaveWebhook([]byte(
			`{"event":"transfer.completed","data":{"id":9876,"reference":"top1-payout-ref","status":"SUCCESSFUL"}}`,
		))
		if err != nil {
			t.Fatalf("parseFlutterwaveWebhook transfer: %v", err)
		}
		if !parsed.supported || parsed.eventType != models.FlutterwaveEventTransferCompleted {
			t.Fatalf("parsed = %+v", parsed)
		}
		if parsed.transactionID != 9876 || parsed.txRef != "top1-payout-ref" {
			t.Fatalf("parsed = %+v", parsed)
		}
	})

	t.Run("transfer event accepts tx_ref alias", func(t *testing.T) {
		parsed, err := parseFlutterwaveWebhook([]byte(
			`{"event":"transfer.completed","data":{"id":"42","tx_ref":"alias-ref"}}`,
		))
		if err != nil {
			t.Fatalf("parseFlutterwaveWebhook transfer alias: %v", err)
		}
		if parsed.transactionID != 42 || parsed.txRef != "alias-ref" {
			t.Fatalf("parsed = %+v", parsed)
		}
	})

	t.Run("unsupported event archived regardless of data shape", func(t *testing.T) {
		for _, raw := range []string{
			`{"event":"refund.completed","data":{"id":1,"tx_ref":"ref"}}`,
			`{"event":"refund.completed","data":[]}`,
			`{"event":"future.event"}`,
		} {
			parsed, err := parseFlutterwaveWebhook([]byte(raw))
			if err != nil {
				t.Fatalf("parseFlutterwaveWebhook(%s): %v", raw, err)
			}
			if parsed.supported {
				t.Fatalf("parsed(%s).supported = true, want false", raw)
			}
			if parsed.eventType == "" {
				t.Fatalf("parsed(%s).eventType is empty", raw)
			}
		}
	})

	invalid := []string{
		``,
		`not-json`,
		`[]`,
		`null`,
		`{}`,
		`{"event":""}`,
		`{"event":"charge.completed"}`,
		`{"event":"charge.completed","data":null}`,
		`{"event":"charge.completed","data":[]}`,
		`{"event":"charge.completed","data":{"tx_ref":"ref"}}`,
		`{"event":"charge.completed","data":{"id":0,"tx_ref":"ref"}}`,
		`{"event":"charge.completed","data":{"id":-1,"tx_ref":"ref"}}`,
		`{"event":"charge.completed","data":{"id":1.5,"tx_ref":"ref"}}`,
		`{"event":"charge.completed","data":{"id":"abc","tx_ref":"ref"}}`,
		`{"event":"charge.completed","data":{"id":1,"tx_ref":""}}`,
		`{"event":"charge.completed","data":{"id":1,"tx_ref":"   "}}`,
		`{"event":"charge.completed","data":{"id":1,"tx_ref":"` + strings.Repeat("a", 129) + `"}}`,
		`{"event":"transfer.completed"}`,
		`{"event":"transfer.completed","data":null}`,
		`{"event":"transfer.completed","data":[]}`,
		`{"event":"transfer.completed","data":{"reference":"ref"}}`,
		`{"event":"transfer.completed","data":{"id":0,"reference":"ref"}}`,
		`{"event":"transfer.completed","data":{"id":1}}`,
		`{"event":"transfer.completed","data":{"id":1,"reference":"   "}}`,
		`{"event":"transfer.completed","data":{"id":1,"reference":"` + strings.Repeat("a", 129) + `"}}`,
	}
	for _, raw := range invalid {
		if _, err := parseFlutterwaveWebhook([]byte(raw)); !errors.Is(err, ErrInvalidWebhookPayload) {
			t.Fatalf("parseFlutterwaveWebhook(%q) error = %v, want ErrInvalidWebhookPayload", raw, err)
		}
	}
}

func TestFlutterwaveWebhookServiceHandleWebhookValidationBeforeStorage(t *testing.T) {
	const hash = "configured-webhook-hash"

	newService := func(configured bool) *FlutterwaveWebhookService {
		return &FlutterwaveWebhookService{
			provider: &fakeFlutterwaveProvider{
				configured: configured,
				hash:       hash,
			},
		}
	}

	if _, err := newService(false).HandleWebhook(
		context.Background(),
		[]byte(`not-json`),
		"wrong-hash",
	); !errors.Is(err, ErrWebhookNotConfigured) {
		t.Fatalf("unconfigured error = %v, want ErrWebhookNotConfigured", err)
	}

	service := newService(true)

	if _, err := service.HandleWebhook(
		context.Background(),
		[]byte(`not-json`),
		"",
	); !errors.Is(err, ErrInvalidWebhookSignature) {
		t.Fatalf("missing hash error = %v, want ErrInvalidWebhookSignature", err)
	}

	if _, err := service.HandleWebhook(
		context.Background(),
		[]byte(`not-json`),
		"wrong-hash",
	); !errors.Is(err, ErrInvalidWebhookSignature) {
		t.Fatalf("bad hash error = %v, want ErrInvalidWebhookSignature", err)
	}

	if _, err := service.HandleWebhook(
		context.Background(),
		[]byte(`not-json`),
		hash,
	); !errors.Is(err, ErrInvalidWebhookPayload) {
		t.Fatalf("malformed payload error = %v, want ErrInvalidWebhookPayload", err)
	}

	if _, err := service.HandleWebhook(
		context.Background(),
		[]byte(`{"event":"charge.completed"}`),
		hash,
	); !errors.Is(err, ErrInvalidWebhookPayload) {
		t.Fatalf("malformed charge payload error = %v, want ErrInvalidWebhookPayload", err)
	}
}

func TestValidateVerifiedIntent(t *testing.T) {
	intent := &models.PaymentIntent{
		Provider:    models.PaymentProviderFlutterwave,
		Currency:    models.CurrencyNGN,
		AmountMinor: 10050,
	}
	verification := &flutterwave.TransactionVerification{
		Currency:    "ngn",
		AmountMinor: 10050,
	}

	if err := validateVerifiedIntent(intent, verification); err != nil {
		t.Fatalf("matching intent failed validation: %v", err)
	}

	amountMismatch := *verification
	amountMismatch.AmountMinor = 10049
	if err := validateVerifiedIntent(intent, &amountMismatch); !errors.Is(err, ErrFlutterwavePaymentMismatch) {
		t.Fatalf("amount mismatch error = %v", err)
	}

	currencyMismatch := *verification
	currencyMismatch.Currency = models.CurrencyUSD
	if err := validateVerifiedIntent(intent, &currencyMismatch); !errors.Is(err, ErrFlutterwavePaymentMismatch) {
		t.Fatalf("currency mismatch error = %v", err)
	}

	providerMismatch := *intent
	providerMismatch.Provider = "other"
	if err := validateVerifiedIntent(&providerMismatch, verification); !errors.Is(err, ErrFlutterwavePaymentMismatch) {
		t.Fatalf("provider mismatch error = %v", err)
	}
}

func TestFlutterwaveErrorText(t *testing.T) {
	if got := flutterwaveErrorText(nil); got != "" {
		t.Fatalf("nil error text = %q, want empty", got)
	}

	long := flutterwaveErrorText(errors.New(strings.Repeat("x", flutterwaveMaxErrorLen+50)))
	if len(long) != flutterwaveMaxErrorLen {
		t.Fatalf("long error text length = %d, want %d", len(long), flutterwaveMaxErrorLen)
	}

	invalidUTF8 := flutterwaveErrorText(errors.New("bad\xfferror"))
	if !strings.Contains(invalidUTF8, "bad") || !strings.Contains(invalidUTF8, "error") {
		t.Fatalf("invalid UTF-8 error text = %q", invalidUTF8)
	}
}
