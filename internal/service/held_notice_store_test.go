package service_test

import (
	"bytes"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	"github.com/oberthci/oberth/internal/store/storetest"
)

//nolint:gochecknoglobals // Each notice test gets its own copy of this accepted run.
var realNoticeBaseline = seedLandedBaseline(landedRepositoryBaseline, func(t *testing.T, state *store.Store) {
	b := batch(t)
	b.Runs[0].Request.Assist = new(true)
	b.Runs[0].Prepared = landedAdmission(t, runID, b.Runs[0].Request)
	if _, err := state.AcceptBatch(t.Context(), b); err != nil {
		t.Fatal(err)
	}
})

func realNoticeFixture(t *testing.T) (*fixture, *store.Store, string, model.HeldNotice) {
	t.Helper()
	return noticeFixtureFromBaseline(t, realNoticeBaseline)
}

func noticeFixtureFromBaseline(t *testing.T, baseline *storetest.Baseline) (*fixture, *store.Store, string, model.HeldNotice) {
	t.Helper()
	f := setup(t)
	path := baseline.Path(t)
	state := openLandedStore(t, f, path)
	useNoticeStore(t, f, state)
	h := model.HeldNotice{Generation: 1, RunID: runID, Step: "build", NodeID: "native-node", PodUID: "native-pod-uid", HeldSince: at().Add(-5 * time.Minute), SecondsAfterOpen: 1200, OpenBy: at(), FirstCommand: stepmodel.NextCall("run_logs", map[string]any{"id": runID, "step": "build"})}
	h.RepairRoute = h.HoldRepairRoute()
	return f, state, path, h
}
func useNoticeStore(t *testing.T, f *fixture, state *store.Store) {
	t.Helper()
	f.c.NewID = rand.Text
	f.c.Runs, f.c.Catalog, f.c.Events = state, state, state
	f.c.HoldStore, f.c.Publications, f.c.Promotions = state, state, state
	f.restart(t)
}
func heldEvent(t *testing.T, state *store.Store) model.AgentEvent {
	t.Helper()
	page, err := state.Events(t.Context(), stateport.EventFilter{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	found := []model.AgentEvent{}
	for _, e := range page.Events {
		if e.Kind == string(model.EventRunHeld) {
			found = append(found, e)
		}
	}
	if len(found) != 1 {
		t.Fatal("held notice was missing or duplicated", found)
	}
	return found[0]
}
func TestBImmutableHeldEventRealStore(t *testing.T) {
	t.Parallel()
	f, state, path, h := realNoticeFixture(t)
	before, err := state.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.s.Held(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	first := heldEvent(t, state)
	checkHeldEventClockNames(t, first.Data, h.SecondsAfterOpen)
	f.offset.Store(int64(2 * time.Hour))
	if err = f.s.Held(t.Context(), h); err != nil {
		t.Fatal("replay at another server clock refused", err)
	}
	repeated := heldEvent(t, state)
	if first.ID != repeated.ID || !first.At.Equal(h.HeldSince) || !bytes.Equal(first.Data, repeated.Data) {
		t.Fatal(first, repeated)
	}
	checkNoticeControl(t, state, before)
	if err = f.s.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = state.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := reopenNoticeStore(t, f, path)
	if err = f.s.Held(t.Context(), h); err != nil {
		t.Fatal("restart replay refused", err)
	}
	replayed := heldEvent(t, reopened)
	if replayed.ID != first.ID || !bytes.Equal(replayed.Data, first.Data) {
		t.Fatal("restart changed immutable event", replayed)
	}
}

func TestIssueActivityKeepsEachHoldStart(t *testing.T) {
	f, state, hold := observationHoldFixture(t)
	run, err := state.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	first := hold.HeldSince
	second := first.Add(time.Minute)
	for i, start := range []time.Time{first, second} {
		hold.Generation, hold.HeldSince = int64(i+1), start
		if err := f.s.ObserveHold(t.Context(), hold); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := f.s.Held(t.Context(), hold.HeldNotice); err != nil {
				t.Fatal(err)
			}
		}
	}
	rows, err := state.IssueActivity(t.Context(), stateport.IssueActivityQuery{
		IssueBranch: stateport.IssueBranch{Repo: run.Repo, Ref: run.Ref}, Since: first, Until: at(),
	})
	if err != nil {
		t.Fatal(err)
	}
	assertIssueHoldStarts(t, rows, first, second)
	assertHoldStatsStartTimes(t, f, first, second)
}

func assertIssueHoldStarts(t *testing.T, rows []model.IssueActivity, first, second time.Time) {
	t.Helper()
	var starts []time.Time
	for _, row := range rows {
		if row.RunID == runID && row.Kind == "hold" && row.Summary == "Waiting for a fix" {
			starts = append(starts, row.Time)
		}
	}
	if len(starts) != 2 || !starts[0].Equal(second) || !starts[1].Equal(first) {
		t.Fatal("issue activity must have one row per generation at its own start", rows)
	}
}

func assertHoldStatsStartTimes(t *testing.T, f *fixture, first, second time.Time) {
	t.Helper()
	f.offset.Store(int64(3 * time.Minute))
	call, err := f.s.PrepareRunHoldStats(t.Context(), holdWorker(), apicontract.RunHoldStatsArgs{ID: runID})
	stats, err := execute(t.Context(), call, err)
	if err != nil || len(stats.Holds) != 2 || stats.Holds[0].Generation != 1 || !stats.Holds[0].OfferedAt.Equal(first) || stats.Holds[1].Generation != 2 || !stats.Holds[1].OfferedAt.Equal(second) {
		t.Fatal("hold statistics use the wrong generation's start", stats.Holds, err)
	}
}

func TestBRefusedNoticeDoesNotBlockFinalResult(t *testing.T) {
	t.Parallel()
	f, state, path, h := realNoticeFixture(t)
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	_, err = raw.ExecContext(t.Context(), `CREATE TRIGGER refuse_notice BEFORE INSERT ON events WHEN NEW.kind='run.held' BEGIN SELECT RAISE(ABORT,'notice refused'); END;`)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.s.Held(t.Context(), h); err == nil {
		t.Fatal("real store did not refuse notice")
	}
	outcome := service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed, NativePhase: new(stepmodel.NativeFailed), Reason: "step failed", Detail: "native detail"}
	if err = f.s.Finished(t.Context(), outcome); err != nil {
		t.Fatal("notice failure blocked native result", err)
	}
	r, err := state.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != outcome.Status || r.Detail != outcome.Detail {
		t.Fatal(r)
	}
	page, err := state.Events(t.Context(), stateport.EventFilter{Limit: 200})
	if err != nil || countEventKind(page, model.EventRunHeld) != 0 || countEventKind(page, model.EventRunFinished) != 1 {
		t.Fatal(page, err)
	}
	if _, err = raw.ExecContext(t.Context(), `DROP TRIGGER refuse_notice`); err != nil {
		t.Fatal(err)
	}
}

func reopenNoticeStore(t *testing.T, f *fixture, path string) *store.Store {
	t.Helper()
	reopened, err := store.Open(t.Context(), path, store.Options{Clock: f.c.Now, Protocol: stateport.DefaultProtocol()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := reopened.Close(); err != nil {
			t.Error(err)
		}
	})
	useNoticeStore(t, f, reopened)
	return reopened
}

func checkNoticeControl(t *testing.T, state *store.Store, before stateport.Run) {
	t.Helper()
	after, err := state.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Revision != before.Revision || after.Status != before.Status {
		t.Fatal("notice changed run control or result", after)
	}
}

// A native deadline can leave less than a whole second when first observed.
func TestHeldNoticeAcceptsZeroCappedTTL(t *testing.T) {
	f, state, _, h := realNoticeFixture(t)
	h.SecondsAfterOpen = 0
	if err := f.s.Held(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(heldEvent(t, state).Data, &payload); err != nil {
		t.Fatal(err)
	}
	if value, ok := payload["seconds_after_open"]; !ok || value != float64(0) {
		t.Fatal("zero capped TTL was lost", payload)
	}
}

func checkHeldEventClockNames(t *testing.T, data []byte, ttl int64) {
	t.Helper()
	var wire map[string]any
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	if wire["seconds_after_open"] != float64(ttl) || wire["remaining_seconds"] != nil {
		t.Fatal("notice changed configured TTL meaning", wire)
	}
}
