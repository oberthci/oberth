package service_test

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// A release with category go-on (#2618 S2) marks the step "go on" before it
// releases it, so the paused run goes on instead of ending; the hold end
// records the category. Any other category never marks the step.
func TestGoOnReleaseMarksTheStepBeforeTheRelease(t *testing.T) {
	for _, category := range []string{"infra", "go-on"} {
		f := heldFixture(t)
		var order []string
		f.holds.GoOnFunc = func(context.Context, stateport.Run, model.LiveHold) error {
			order = append(order, "go on")
			return nil
		}
		stop := f.holds.Stop
		f.holds.Stop = func(ctx context.Context, r stateport.Run, h model.LiveHold) error {
			order = append(order, "release")
			return stop(ctx, r, h)
		}
		call, err := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), apicontract.RunHoldReleaseArgs{ID: runID, Category: category})
		if _, err = execute(t.Context(), call, err); err != nil {
			t.Fatal(err)
		}
		want := []string{"release"}
		if category == "go-on" {
			want = []string{"go on", "release"}
		}
		if !slices.Equal(order, want) {
			t.Fatal("category", category, "calls", order)
		}
		page, err := f.store.Events(t.Context(), stateport.EventFilter{RunIDs: []string{runID}, Kinds: []model.EventKind{model.EventRunHoldEnded}, Limit: 20, InitialHistory: true})
		if err != nil || len(page.Events) != 1 {
			t.Fatal("hold end not recorded", page, err)
		}
		var end model.HoldEnd
		if err = json.Unmarshal(page.Events[0].Data, &end); err != nil || end.Outcome != "released" || end.Category != category {
			t.Fatal("hold end does not record the category", category, end, err)
		}
	}
}
