package tasks

import (
	"context"
	"errors"
	"testing"

	"github.com/hibiken/asynq"
)

func TestNewFlutterwaveWebhookTask(t *testing.T) {
	task, err := NewFlutterwaveWebhookTask("event-123")
	if err != nil {
		t.Fatalf("NewFlutterwaveWebhookTask: %v", err)
	}
	if task.Type() != TypeFlutterwaveWebhook {
		t.Fatalf("task type = %q, want %q", task.Type(), TypeFlutterwaveWebhook)
	}
	if got := string(task.Payload()); got != `{"event_id":"event-123"}` {
		t.Fatalf("task payload = %q", got)
	}
}

type fakeFlutterwaveProcessor struct {
	eventID string
	calls   int
	err     error
}

func (f *fakeFlutterwaveProcessor) ProcessWebhook(
	ctx context.Context,
	eventID string,
) error {
	f.calls++
	f.eventID = eventID
	return f.err
}

func TestFlutterwaveWebhookHandler(t *testing.T) {
	t.Run("processes task event id", func(t *testing.T) {
		processor := &fakeFlutterwaveProcessor{}
		handler := NewFlutterwaveWebhookHandler(processor)
		task, err := NewFlutterwaveWebhookTask("event-123")
		if err != nil {
			t.Fatalf("NewFlutterwaveWebhookTask: %v", err)
		}

		if err := handler.Handle(context.Background(), task); err != nil {
			t.Fatalf("Handle: %v", err)
		}
		if processor.calls != 1 || processor.eventID != "event-123" {
			t.Fatalf("processor = %+v", processor)
		}
	})

	t.Run("propagates processor error for asynq retry", func(t *testing.T) {
		processor := &fakeFlutterwaveProcessor{err: errors.New("provider unavailable")}
		handler := NewFlutterwaveWebhookHandler(processor)
		task, err := NewFlutterwaveWebhookTask("event-123")
		if err != nil {
			t.Fatalf("NewFlutterwaveWebhookTask: %v", err)
		}

		if err := handler.Handle(context.Background(), task); err == nil {
			t.Fatal("Handle should fail when processor fails")
		}
	})

	t.Run("rejects malformed payload", func(t *testing.T) {
		processor := &fakeFlutterwaveProcessor{}
		handler := NewFlutterwaveWebhookHandler(processor)
		if err := handler.Handle(
			context.Background(),
			asynq.NewTask(TypeFlutterwaveWebhook, []byte(`not-json`)),
		); err == nil {
			t.Fatal("malformed task payload should fail")
		}
		if processor.calls != 0 {
			t.Fatalf("processor calls = %d, want 0", processor.calls)
		}
	})

	t.Run("rejects missing event id", func(t *testing.T) {
		processor := &fakeFlutterwaveProcessor{}
		handler := NewFlutterwaveWebhookHandler(processor)
		if err := handler.Handle(
			context.Background(),
			asynq.NewTask(TypeFlutterwaveWebhook, []byte(`{"event_id":""}`)),
		); err == nil {
			t.Fatal("missing event id should fail")
		}
		if processor.calls != 0 {
			t.Fatalf("processor calls = %d, want 0", processor.calls)
		}
	})
}
