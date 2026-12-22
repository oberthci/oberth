package service_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestHoldGapsReportedRefusalPersistsOnceAndEndsWithTimes(t *testing.T) {
	f, db, h := observationHoldFixture(t)
	h.Actionable, h.Reason = false, "secret step follows"
	h.HeldSince, h.OpenBy = f.c.Now().Add(-10*time.Minute), f.c.Now().Add(5*time.Minute)
	h.OfferedAt = f.c.Now()
	f.holds.setLive(runID, []model.LiveHold{h})
	c := holdWorker()
	assertReportedBlockBeforeList(t, f, db, h)
	for range 2 {
		call, err := f.s.PrepareRunHoldList(t.Context(), c, apicontract.RunHoldListArgs{ID: runID})
		page, err := execute(t.Context(), call, err)
		if err != nil {
			t.Fatal(err)
		}
		assertListedRefusal(t, page, h)
		f.offset.Store(int64(2 * time.Minute))
	}
	stats, err := db.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: f.c.Now().Add(-time.Hour), Until: f.c.Now().Add(time.Hour)})
	if err != nil || len(stats.Totals.Refusals) != 1 || stats.Totals.Refusals[0].Count != 1 {
		t.Fatal(stats, err)
	}
	h.State = "expired"
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	events, err := db.Events(t.Context(), stateport.EventFilter{RunIDs: []string{runID}, Kinds: []model.EventKind{model.EventRunHoldEnded}, InitialHistory: true, Limit: 20})
	if err != nil || len(events.Events) != 1 {
		t.Fatal(events, err)
	}
	var end model.HoldEnd
	raw := events.Events[0].Data
	if err = json.Unmarshal(raw, &end); err != nil {
		t.Fatal(err)
	}
	equalHoldGaps(t, []any{end.HeldSince, end.OfferedAt, end.OpenBy, len(end.Refusals), strings.Contains(string(raw), "0001-01-01")}, []any{h.HeldSince, h.OfferedAt, h.OpenBy, 1, false})
}

func TestHoldGapsObserverDeliveryAndInspectionLeaveParticipants(t *testing.T) {
	f, db, h := observationHoldFixture(t)
	c := holdWorker()
	c.PassiveRead = true
	before, err := db.HoldParticipants(t.Context(), stateport.HoldAction{RunID: runID, NodeID: h.NodeID, PodUID: h.PodUID, Cycle: &stateport.AssistCycleChange{Generation: h.Generation, NativeUID: "uid"}})
	if err != nil {
		t.Fatal(err)
	}
	if err = f.s.RecordHoldDelivery(t.Context(), c, []model.HeldNotice{h.HeldNotice}, f.c.Now()); err != nil {
		t.Fatal(err)
	}
	if err = f.s.RecordHoldEventDelivery(t.Context(), c, []model.AgentEvent{{Kind: string(model.EventRunHeld), RunID: runID, ID: 1}}, f.c.Now()); err != nil {
		t.Fatal(err)
	}
	call, err := f.s.PrepareRunHoldList(t.Context(), c, apicontract.RunHoldListArgs{ID: runID})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	after, err := db.HoldParticipants(t.Context(), stateport.HoldAction{RunID: runID, NodeID: h.NodeID, PodUID: h.PodUID, Cycle: &stateport.AssistCycleChange{Generation: h.Generation, NativeUID: "uid"}})
	if err != nil || len(before) != 0 || len(after) != 0 {
		t.Fatal(before, after, err)
	}
}

func assertListedRefusal(t *testing.T, page apicontract.HoldPage, h model.LiveHold) {
	t.Helper()
	equalHoldGaps(t, len(page.Holds), 1)
	equalHoldGaps(t, len(page.Holds[0].Refusals), 1)
	r := page.Holds[0].Refusals[0]
	equalHoldGaps(t, []any{r.Actor, r.Generation, r.Step, r.Label}, []any{"native", h.Generation, h.Step, ""})
}

func TestHoldListBlockedNeverWrites(t *testing.T) {
	f := heldFixture(t)
	h := fixtureHold(runID)
	h.Actionable, h.Reason = false, "secret step follows"
	f.holds.setLive(runID, []model.LiveHold{h})
	before := len(f.store.native.Audits())
	for range 2 {
		participationPage(t, t.Context(), f)
	}
	if len(f.store.native.Audits()) != before || f.store.Calls()["RefuseHold"] != 0 {
		t.Fatal("hold list wrote blocked refusal", f.store.Calls())
	}
}

func assertReportedBlockBeforeList(t *testing.T, f *fixture, db *store.Store, h model.LiveHold) {
	t.Helper()
	for range 2 {
		if err := f.s.ObserveHold(t.Context(), h); err != nil {
			t.Fatal(err)
		}
	}
	statsBefore, err := db.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: f.c.Now().Add(-time.Hour), Until: f.c.Now().Add(time.Hour)})
	if err != nil || len(statsBefore.Totals.Refusals) != 1 || statsBefore.Totals.Refusals[0].Count != 1 {
		t.Fatal("blocked hold unrecorded before listing", statsBefore, err)
	}
}
