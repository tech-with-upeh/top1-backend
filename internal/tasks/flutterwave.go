package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/hibiken/asynq"
)

const (
	QueueFlutterwaveWebhooks = "flutterwave_webhooks"

	TypeFlutterwaveWebhook = "flutterwave:webhook"
)

type FlutterwaveWebhookPayload struct {
	EventID string `json:"event_id"`
}

func NewFlutterwaveWebhookTask(eventID string) (*asynq.Task, error) {
	payload, err := json.Marshal(FlutterwaveWebhookPayload{EventID: eventID})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeFlutterwaveWebhook, payload), nil
}

// EnqueueFlutterwaveWebhook queues processing for one archived webhook event.
// The task ID includes the event's attempt count so a later provider re-delivery
// of a failed event can enqueue a fresh task while duplicate active deliveries
// still dedupe.
func (c *Client) EnqueueFlutterwaveWebhook(
	ctx context.Context,
	eventID string,
	attempt int32,
) error {
	task, err := NewFlutterwaveWebhookTask(eventID)
	if err != nil {
		return err
	}

	_, err = c.client.EnqueueContext(
		ctx,
		task,
		asynq.Queue(QueueFlutterwaveWebhooks),
		asynq.TaskID(fmt.Sprintf("flutterwave-webhook:%s:%d", eventID, attempt)),
		asynq.MaxRetry(5),
		asynq.Timeout(2*time.Minute),
	)
	if errors.Is(err, asynq.ErrTaskIDConflict) {
		return nil
	}
	return err
}
