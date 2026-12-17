package service_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func readOpenHoldSnapshot(t *testing.T, f *fixture, q apicontract.EventsWaitArgs) apicontract.EventResult {
	t.Helper()
	call, err := f.s.PrepareEventsWait(t.Context(), workerCaller(), q)
	if err != nil {
		t.Fatal(err)
	}
	out, err := call(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestEventOpenHoldSnapshotScopeAndPaging(t *testing.T) {
	f := heldFixture(t)
	original, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	// Exceed the shared live-run reader's page size, with a foreign identity
	// in the same repository and an owned run outside the credential scope.
	for i := range stateport.RunPageLimit + 2 {
		r := original.Clone()
		r.ID, r.Sequence = fmt.Sprintf("%032x", i+100), 0
		f.store.native.SeedRun(r)
	}
	for _, foreign := range []bool{false, true} {
		r := original.Clone()
		r.ID, r.Sequence = fmt.Sprintf("%032x", 9000+boolIndex(foreign)), 0
		if foreign {
			r.Origin.Actor = "other-agent"
		} else {
			r.Repo = "origin/hidden"
		}
		f.store.native.SeedRun(r)
	}
	f.holds.Listing = func(_ context.Context, r stateport.Run) ([]model.LiveHold, error) {
		return []model.LiveHold{fixtureHold(r.ID)}, nil
	}
	out := readOpenHoldSnapshot(t, f, apicontract.EventsWaitArgs{Own: true, Snapshot: true})
	seen := map[string]bool{}
	for _, e := range out.OpenHolds {
		if seen[e.RunID] || e.Repo != repository || e.RunID == fmt.Sprintf("%032x", 9001) {
			t.Fatal("duplicated or foreign hold", e)
		}
		seen[e.RunID] = true
	}
	if len(seen) != stateport.RunPageLimit+3 {
		t.Fatal("snapshot truncated open holds", len(seen))
	}
}

func boolIndex(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestEventOpenHoldSnapshotRespectsFilters(t *testing.T) {
	for _, test := range []struct {
		q    apicontract.EventsWaitArgs
		want int
	}{
		{apicontract.EventsWaitArgs{Own: true, Snapshot: true, RunIDs: []string{runID[:8]}}, 1},
		{apicontract.EventsWaitArgs{Own: true, Snapshot: true, Repos: []string{"widget"}}, 1},
		{apicontract.EventsWaitArgs{Own: true, Snapshot: true, RefsGlob: []string{"refs/heads/topic"}}, 1},
		{apicontract.EventsWaitArgs{Own: true, Snapshot: true, RefsGlob: []string{"refs/heads/elsewhere"}}, 0},
		{apicontract.EventsWaitArgs{Own: true, Snapshot: true, Kinds: []string{"run.finished"}}, 0},
		{apicontract.EventsWaitArgs{Own: true, Snapshot: true, AfterID: new(int64(0))}, 0},
		{apicontract.EventsWaitArgs{Snapshot: true}, 0},
	} {
		f := heldFixture(t)
		if out := readOpenHoldSnapshot(t, f, test.q); len(out.OpenHolds) != test.want {
			t.Fatal("snapshot ignored filters", test.q, out)
		}
	}
}
