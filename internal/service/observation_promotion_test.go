package service

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestTaskPromotionDeadlineProof(t *testing.T) {
	start := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name                  string
		status                model.PromotionStatus
		finish, publication   time.Duration
		settled, timeout, gap bool
	}{
		{"finished before deadline", model.PromotionFailed, 9 * time.Second, 0, true, false, false},
		{"finished after deadline", model.PromotionFailed, 11 * time.Second, 0, true, true, false},
		{"delivered before deadline", model.PromotionPassed, 9 * time.Second, 9 * time.Second, true, false, false},
		{"delivered after deadline", model.PromotionPassed, 9 * time.Second, 11 * time.Second, true, true, false},
		{"publication still pending", model.PromotionPassed, 9 * time.Second, 9 * time.Second, false, true, false},
		{"pending read with committed finish", model.PromotionPending, 9 * time.Second, 0, false, false, true},
		{"unknown finish time", model.PromotionFailed, 0, 0, true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := apicontract.PromotionWaitResult{Promotion: &model.Promotion{ID: "promotion", Status: tc.status}}
			page := model.EventPage{}
			if tc.finish != 0 {
				page.Events = []model.AgentEvent{{PromotionID: "promotion", At: start.Add(tc.finish)}}
			}
			if tc.publication != 0 {
				status := model.PublicationDelivered
				if !tc.settled {
					status = model.PublicationPending
				}
				out.Publication = &model.Publication{Status: status, UpdatedAt: start.Add(tc.publication)}
			}
			got := promotionDeadline(out, tc.settled, page, start.Add(10*time.Second))
			if got.TimedOut != tc.timeout || got.SnapshotNeeded != tc.gap {
				t.Fatal("promotion deadline lost its proof boundary", got)
			}
		})
	}
}
