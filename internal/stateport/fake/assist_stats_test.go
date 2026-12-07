package fake

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestAssistStatsFakeCancellationAfterReadBoundary(t *testing.T) {
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	f := NewRuns(func() time.Time { return now })
	f.data.runs["run"] = stateport.Run{
		RunSummary: stepmodel.RunSummary{ID: "run", Repo: "origin/team/repo", CreatedAt: now.Add(-time.Hour)},
		Origin:     model.RunOrigin{RunCause: model.RunCause{AssistRequested: true}},
		Assistance: model.AssistHistory{Cycles: []model.AssistCycle{{Step: "build", Outcome: "expired"}}},
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.Before = func(operation string, write bool) error {
		if operation != "AssistStats" || write {
			t.Fatal("wrong boundary", operation, write)
		}
		cancel()
		return nil
	}
	got, err := f.AssistStats(ctx, stateport.AssistStatsFilter{Since: now.Add(-2 * time.Hour), Until: now})
	if !errors.Is(err, context.Canceled) || got.Totals.HoldsOffered != 0 {
		t.Fatal("fake reader ignored cancellation after its boundary", got, err)
	}
}
