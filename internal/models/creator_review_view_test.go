package models

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"uuid"
)

func TestCreatorReviewToViewNormalizesAccountsToSortedArray(t *testing.T) {
	accountA := uuid.New()
	accountB := uuid.New()
	now := time.Date(2026, 12, 18, 16, 19, 54, 0, time.UTC)
	review := &CreatorReview{
		ID:        uuid.New(),
		ProfileID: uuid.New(),
		UserID:    uuid.New(),
		Status:    CreatorReviewApproved,
		Signals: CreatorReviewSignals{
			Accounts: map[string]CreatorAccountSignal{
				accountA.String(): {
					SocialAccountID: accountA,
					Platform:        "tiktok",
					Handle:          "zeta",
					Status:          CreatorSignalStatusOK,
					FetchedAt:       &now,
				},
				accountB.String(): {
					SocialAccountID: accountB,
					Platform:        "instagram",
					Handle:          "alpha",
					Status:          CreatorSignalStatusNotFound,
					Error:           "social profile not found",
					FetchedAt:       &now,
				},
			},
		},
		CreatedAt: now,
		UpdatedAt: now,
	}

	view := CreatorReviewToView(review)
	if len(view.Signals.Accounts) != 2 {
		t.Fatalf("accounts = %d, want 2", len(view.Signals.Accounts))
	}
	if view.Signals.Accounts[0].Platform != "instagram" ||
		view.Signals.Accounts[1].Platform != "tiktok" {
		t.Fatalf("accounts order = %+v", view.Signals.Accounts)
	}

	encoded, err := json.Marshal(view)
	if err != nil {
		t.Fatalf("marshal view: %v", err)
	}
	body := string(encoded)
	if !strings.Contains(body, `"accounts":[`) ||
		strings.Contains(body, `"accounts":{`) {
		t.Fatalf("signals.accounts is not an array: %s", body)
	}
	if !strings.Contains(body, accountA.String()) ||
		!strings.Contains(body, accountB.String()) {
		t.Fatalf("social account ids missing from array items: %s", body)
	}

	detailView := CreatorReviewDetailToView(&CreatorReviewDetail{
		Review: *review,
		Profile: CreatorReviewProfile{
			ID: review.ProfileID,
		},
	})
	if len(detailView.Review.Signals.Accounts) != 2 ||
		detailView.SocialAccounts == nil {
		t.Fatalf("detail view = %+v", detailView)
	}
}
