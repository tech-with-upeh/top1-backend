package tasks

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hibiken/asynq"
)

// CreatorReviewProcessor is implemented by services.CreatorReviewService.
type CreatorReviewProcessor interface {
	Enrich(ctx context.Context, profileID string) error
	AutoDecide(ctx context.Context, reviewID string) error
}

type CreatorReviewHandler struct {
	processor CreatorReviewProcessor
}

func NewCreatorReviewHandler(processor CreatorReviewProcessor) *CreatorReviewHandler {
	return &CreatorReviewHandler{processor: processor}
}

func (h *CreatorReviewHandler) HandleCreatorEnrich(
	ctx context.Context,
	task *asynq.Task,
) error {
	var payload CreatorEnrichPayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		return fmt.Errorf("decode creator enrich payload: %w", err)
	}
	if payload.ProfileID == "" {
		return fmt.Errorf("missing profile id")
	}

	return h.processor.Enrich(ctx, payload.ProfileID)
}

func (h *CreatorReviewHandler) HandleCreatorAutoDecide(
	ctx context.Context,
	task *asynq.Task,
) error {
	var payload CreatorAutoDecidePayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		return fmt.Errorf("decode creator auto-decide payload: %w", err)
	}
	if payload.ReviewID == "" {
		return fmt.Errorf("missing review id")
	}

	return h.processor.AutoDecide(ctx, payload.ReviewID)
}
