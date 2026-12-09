package service_test

import (
	"context"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"testing"
)

func TestRunViewsUseOpenCyclesAndPreserveLiveUpgradeRead(t *testing.T) {
	f := heldFixture(t)
	assertOpenViewMembership(t, f, 0, 1)
	q := openFixtureCycle(t, f, runID)
	assertOpenViewMembership(t, f, 1, 0)
	closeFixtureCycle(t, f, q)
	// The native helper still reports held, but the released cycle is not current work.
	assertOpenViewMembership(t, f, 0, 1)
}

func assertOpenViewMembership(t *testing.T, f *fixture, held, running int) {
	t.Helper()
	oldListing := f.holds.Listing
	f.holds.Listing = func(context.Context, stateport.Run) ([]model.LiveHold, error) {
		t.Fatal("UI count consulted native holds")
		return nil, nil
	}
	call, err := f.s.Views().Counts.Handler.Prepare(t.Context(), workerCaller(), apicontract.UpstreamViewArgs{Held: true, ByRepo: true})
	counts, err := execute(t.Context(), call, err)
	f.holds.Listing = oldListing
	if err != nil || counts.Held == nil || *counts.Held != held {
		t.Fatal("wrong open-cycle count", counts, err)
	}
	for _, v := range []struct {
		view string
		want int
	}{{"held", held}, {"running", running}} {
		call, err := f.s.Service.PrepareRunList(t.Context(), workerCaller(), apicontract.RunListArgs{View: v.view})
		page, err := execute(t.Context(), call, err)
		if err != nil || len(page.Runs) != v.want {
			t.Fatal("wrong view membership", v, page, err)
		}
	}
	callLegacy, err := f.s.Service.PrepareRunList(t.Context(), workerCaller(), apicontract.RunListArgs{Held: true})
	legacy, err := execute(t.Context(), callLegacy, err)
	if err != nil || len(legacy.Runs) != 1 {
		t.Fatal("upgrade live-hold read changed", legacy, err)
	}
}

func openFixtureCycle(t *testing.T, f *fixture, id string) stateport.HoldAction {
	t.Helper()
	r, err := f.store.Run(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	h := fixtureHold(id)
	q := stateport.HoldAction{RunID: id, Revision: r.Revision, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "pickup", NativeUID: r.Origin.NativeUID(), Generation: h.Generation}}
	if err = f.store.native.Assist(t.Context(), stateport.Action{Actor: "operator"}, q); err != nil {
		t.Fatal(err)
	}
	return q
}
func closeFixtureCycle(t *testing.T, f *fixture, q stateport.HoldAction) {
	t.Helper()
	r, err := f.store.Run(t.Context(), q.RunID)
	if err != nil {
		t.Fatal(err)
	}
	q.Revision = r.Revision
	q.Cycle.Operation = "finish"
	q.Cycle.Outcome = "abandoned"
	if err = f.store.native.Assist(t.Context(), stateport.Action{Actor: "operator"}, q); err != nil {
		t.Fatal(err)
	}
}
