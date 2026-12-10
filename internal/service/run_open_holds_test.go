package service_test

import (
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"testing"
)

func TestRunViewsShareLiveHeldMembershipAndKeepRunningCycleFilter(t *testing.T) {
	f := heldFixture(t)
	assertLiveViewMembership(t, f, 1, 1)
	q := openFixtureCycle(t, f, runID)
	assertLiveViewMembership(t, f, 1, 0)
	closeFixtureCycle(t, f, q)
	// CLI held reads retain the helper observation, even after its cycle closes.
	assertLiveViewMembership(t, f, 1, 1)
	f.holds.setLive(runID, nil)
	assertLiveViewMembership(t, f, 0, 1)
}

func assertLiveViewMembership(t *testing.T, f *fixture, held, running int) {
	t.Helper()
	call, err := f.s.Views().Counts.Handler.Prepare(t.Context(), workerCaller(), apicontract.UpstreamViewArgs{Held: true, ByRepo: true})
	counts, err := execute(t.Context(), call, err)
	if err != nil || counts.Held == nil || *counts.Held != held {
		t.Fatal("wrong live count", counts, err)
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
	if err != nil || len(legacy.Runs) != held {
		t.Fatal("live reads disagree", legacy, err)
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
