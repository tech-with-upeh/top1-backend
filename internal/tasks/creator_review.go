package tasks

import (
	"context"
	"encoding/json"
	"time"

	"github.com/hibiken/asynq"
)

const (
	QueueCreatorReviews = "creator_reviews"

	TypeCreatorEnrich     = "creator:enrich"
	TypeCreatorAutoDecide = "creator:auto-decide"
)

type CreatorEnrichPayload struct {
	ProfileID string `json:"profile_id"`
}

type CreatorAutoDecidePayload struct {
	ReviewID string `json:"review_id"`
}

func NewCreatorEnrichTask(profileID string) (*asynq.Task, error) {
	payload, err := json.Marshal(CreatorEnrichPayload{ProfileID: profileID})
	if err != nil {
		return nil, err
	}

	return asynq.NewTask(TypeCreatorEnrich, payload), nil
}

func NewCreatorAutoDecideTask(reviewID string) (*asynq.Task, error) {
	payload, err := json.Marshal(CreatorAutoDecidePayload{ReviewID: reviewID})
	if err != nil {
		return nil, err
	}

	return asynq.NewTask(TypeCreatorAutoDecide, payload), nil
}

// EnqueueCreatorEnrich queues the social metrics fetch for a creator profile.
func (c *Client) EnqueueCreatorEnrich(ctx context.Context, profileID string) error {
	task, err := NewCreatorEnrichTask(profileID)
	if err != nil {
		return err
	}

	_, err = c.client.EnqueueContext(
		ctx,
		task,
		asynq.Queue(QueueCreatorReviews),
		asynq.MaxRetry(3),
		asynq.Timeout(3*time.Minute),
	)

	return err
}

// EnqueueCreatorAutoDecide schedules the deadline decision for a review.
func (c *Client) EnqueueCreatorAutoDecide(
	ctx context.Context,
	reviewID string,
	at time.Time,
) error {
	task, err := NewCreatorAutoDecideTask(reviewID)
	if err != nil {
		return err
	}

	_, err = c.client.EnqueueContext(
		ctx,
		task,
		asynq.Queue(QueueCreatorReviews),
		asynq.ProcessAt(at),
		asynq.MaxRetry(5),
		asynq.Timeout(30*time.Second),
	)

	return err
}
