package tasks

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hibiken/asynq"
)

// FlutterwaveWebhookProcessor is implemented by
// services.FlutterwaveWebhookService.
type FlutterwaveWebhookProcessor interface {
	ProcessWebhook(ctx context.Context, eventID string) error
}

type FlutterwaveWebhookHandler struct {
	processor FlutterwaveWebhookProcessor
}

func NewFlutterwaveWebhookHandler(
	processor FlutterwaveWebhookProcessor,
) *FlutterwaveWebhookHandler {
	return &FlutterwaveWebhookHandler{processor: processor}
}

func (h *FlutterwaveWebhookHandler) Handle(
	ctx context.Context,
	task *asynq.Task,
) error {
	var payload FlutterwaveWebhookPayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		return fmt.Errorf("decode flutterwave webhook payload: %w", err)
	}
	if payload.EventID == "" {
		return fmt.Errorf("missing flutterwave webhook event id")
	}

	return h.processor.ProcessWebhook(ctx, payload.EventID)
}
