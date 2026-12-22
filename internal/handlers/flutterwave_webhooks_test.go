package handlers

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"top1/internal/services"

	"github.com/gin-gonic/gin"
)

type fakeFlutterwaveWebhookService struct {
	body    []byte
	hash    string
	outcome string
	err     error
	calls   int
}

func (f *fakeFlutterwaveWebhookService) HandleWebhook(
	ctx context.Context,
	raw []byte,
	hashHeader string,
) (string, error) {
	f.calls++
	f.body = append([]byte(nil), raw...)
	f.hash = hashHeader
	return f.outcome, f.err
}

func TestFlutterwaveWebhookHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)

	serve := func(
		t *testing.T,
		service *fakeFlutterwaveWebhookService,
		body []byte,
		hash string,
	) *httptest.ResponseRecorder {
		t.Helper()
		handler := NewFlutterwaveWebhookHandler(service)
		router := gin.New()
		router.POST("/api/v1/webhooks/flutterwave", handler.Handle)

		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(
			http.MethodPost,
			"/api/v1/webhooks/flutterwave",
			bytes.NewReader(body),
		)
		request.Header.Set("Content-Type", "application/json")
		if hash != "" {
			request.Header.Set("verif-hash", hash)
		}
		router.ServeHTTP(recorder, request)
		return recorder
	}

	t.Run("accepted delivery returns 200", func(t *testing.T) {
		service := &fakeFlutterwaveWebhookService{outcome: "queued"}
		payload := []byte(`{"event":"charge.completed","data":{"id":1,"tx_ref":"ref"}}`)

		recorder := serve(t, service, payload, "secret-hash")
		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
		}
		if service.calls != 1 {
			t.Fatalf("service calls = %d, want 1", service.calls)
		}
		if string(service.body) != string(payload) {
			t.Fatalf("service body = %q, want %q", service.body, payload)
		}
		if service.hash != "secret-hash" {
			t.Fatalf("service hash = %q", service.hash)
		}
	})

	cases := []struct {
		name       string
		serviceErr error
		wantStatus int
	}{
		{
			name:       "unconfigured returns 503",
			serviceErr: services.ErrWebhookNotConfigured,
			wantStatus: http.StatusServiceUnavailable,
		},
		{
			name:       "bad signature returns 401",
			serviceErr: services.ErrInvalidWebhookSignature,
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "malformed payload returns 400",
			serviceErr: services.ErrInvalidWebhookPayload,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "unexpected error returns 500",
			serviceErr: errors.New("database unavailable"),
			wantStatus: http.StatusInternalServerError,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			service := &fakeFlutterwaveWebhookService{err: tc.serviceErr}
			recorder := serve(t, service, []byte(`{}`), "")
			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d, body = %s",
					recorder.Code, tc.wantStatus, recorder.Body.String())
			}
			if service.calls != 1 {
				t.Fatalf("service calls = %d, want 1", service.calls)
			}
		})
	}

	t.Run("oversized payload returns 413 without calling service", func(t *testing.T) {
		service := &fakeFlutterwaveWebhookService{}
		oversized := bytes.Repeat([]byte("a"), flutterwaveWebhookMaxBytes+1)

		recorder := serve(t, service, oversized, "secret-hash")
		if recorder.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", recorder.Code)
		}
		if service.calls != 0 {
			t.Fatalf("service calls = %d, want 0", service.calls)
		}
	})
}
