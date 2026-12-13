package service_test

import (
	"context"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"testing"
)

func TestPatchFactsHoldListAndGetUseCurrentRun(t *testing.T) {
	f := heldFixture(t)
	// The native observer closes the hold. A terminal summary alone cannot
	// prove that a helper has exited, including after a native failure.
	f.holds.Listing = func(_ context.Context, r stateport.Run) ([]model.LiveHold, error) {
		if r.Status == stepmodel.RunPassed {
			return nil, nil
		}
		return []model.LiveHold{fixtureHold(r.ID)}, nil
	}
	list, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	get, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Status = stepmodel.RunPassed
	f.store.native.SeedRun(r)
	page, err := list(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	record, err := get(t.Context())
	if err != nil || len(page.Holds) != 0 || len(record.Holds) != 0 || record.Held || record.DisplayReason == stepmodel.ReasonHeld {
		t.Fatal("hold reads disagree after run ends", page, record, err)
	}
}
