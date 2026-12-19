package service_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestHoldRecordExpiryClocks(t *testing.T) {
	for _, reason := range []string{"notice window", "assist window", "native deadline", "4h hold cap"} {
		t.Run(reason, func(t *testing.T) {
			checkHoldRecordExpiryClock(t, reason)
		})
	}
}

func checkHoldRecordExpiryClock(t *testing.T, reason string) {
	t.Helper()
	f := heldFixture(t)
	if _, err := claimHold(t, f, holdWorker(), nil); err != nil {
		t.Fatal(err)
	}
	h := fixtureHold(runID)
	h.State, h.ClockReason, h.Actionable = "expired", reason, false
	for range 2 {
		if err := f.s.ObserveHold(t.Context(), h); err != nil {
			t.Fatal(err)
		}
	}
	events, err := f.store.Events(t.Context(), stateport.EventFilter{RunIDs: []string{runID}, Kinds: []model.EventKind{model.EventRunHoldEnded}, Limit: 20, InitialHistory: true})
	if err != nil || len(events.Events) != 1 {
		t.Fatal(events, err)
	}
	var end model.HoldEnd
	if err = json.Unmarshal(events.Events[0].Data, &end); err != nil || end.Reason != reason {
		t.Fatalf("end=%+v err=%v", end, err)
	}
	r, err := f.store.Run(t.Context(), runID)
	if err != nil || len(r.Assistance.Cycles) != 1 || r.Assistance.Cycles[0].Cause != reason {
		t.Fatal(r.Assistance, err)
	}
}

func TestHoldRecordLookedIsNotRepair(t *testing.T) {
	f := heldFixture(t)
	c := holdWorker()
	f.logs.ReadFunc = func(context.Context, stateport.Run, apicontract.RunLogsArgs) (apicontract.LogResult, error) {
		return apicontract.LogResult{Content: "failure", Selection: logcontract.Selector{Step: "build", StepSet: true}}, nil
	}
	for i := range 2 {
		if i == 1 {
			c.Agent, c.LeaseSession = "helper", "session-two"
		}
		call, err := f.s.PrepareRunLogs(t.Context(), c, apicontract.RunLogsArgs{ID: runID, Step: "build"})
		if _, err = execute(t.Context(), call, err); err != nil {
			t.Fatal(err)
		}
	}
	assertParticipation(t, t.Context(), f, "lane@box looked 0s ago; helper@box looked 0s ago")
	h := fixtureHold(runID)
	h.State, h.ClockReason = "expired", "notice window"
	f.offset.Store(int64(time.Minute))
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	events, err := f.store.Events(t.Context(), stateport.EventFilter{RunIDs: []string{runID}, Kinds: []model.EventKind{model.EventRunHoldEnded}, Limit: 20, InitialHistory: true})
	if err != nil || len(events.Events) != 1 {
		t.Fatal(events, err)
	}
	var end struct {
		Participants []struct {
			Working bool
			Actions map[string]time.Time
		}
	}
	if err = json.Unmarshal(events.Events[0].Data, &end); err != nil || len(end.Participants) != 2 {
		t.Fatal(string(events.Events[0].Data), err)
	}
	for _, p := range end.Participants {
		if p.Working || !p.Actions["looked"].Equal(at()) {
			t.Fatal(p)
		}
	}
}

func TestHoldRecordUnopenedExpiryReason(t *testing.T) {
	f, db, h := observationHoldFixture(t)
	h.State, h.ClockReason, h.Actionable = "expired", "notice window", false
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	events, err := db.Events(t.Context(), stateport.EventFilter{RunIDs: []string{runID}, Kinds: []model.EventKind{model.EventRunHoldEnded}, InitialHistory: true, Limit: 20})
	if err != nil || len(events.Events) != 1 {
		t.Fatal(events, err)
	}
	var end model.HoldEnd
	if err = json.Unmarshal(events.Events[0].Data, &end); err != nil || end.Outcome != "expired" || end.Reason != "notice window" || len(end.Participants) != 0 {
		t.Fatal(end, err)
	}
	stats, err := db.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: f.c.Now().Add(-time.Hour), Until: f.c.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	got := []any{stats.Totals.HoldsOffered, stats.Totals.ExpiredHolds, stats.Totals.HoldsOpened, stats.Totals.ExpiredHoldReasons}
	want := []any{1, 1, 0, []model.AssistReasonCount{{Reason: "notice window", Count: 1}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(stats)
	}
	r, err := db.Run(t.Context(), runID)
	if err != nil || len(r.Assistance.Cycles) != 0 {
		t.Fatal("unopened expiry created a repair cycle", r.Assistance, err)
	}
	assistState(t, f, "expired")
	checkListedEndWord(t, f, h.Generation, "expired")
}
