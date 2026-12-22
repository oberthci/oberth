package service_test

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestLateFirstOfferKeepsNoticeImmutableAndEndTimeDurable(t *testing.T) {
	f, db, h := endingFixture(t)
	if err := f.s.Held(t.Context(), h.HeldNotice); err != nil {
		t.Fatal(err)
	}
	first := heldEvent(t, db)
	var notice model.HeldNotice
	if err := json.Unmarshal(first.Data, &notice); err != nil || !notice.OfferedAt.IsZero() {
		t.Fatal("initial notice must not invent an offer time", notice, err)
	}
	f.offset.Store(int64(10 * time.Minute))
	h.OfferedAt = f.c.Now()
	h.OpenBy = h.OfferedAt.Add(5 * time.Minute)
	h.HoldDeadline = h.OpenBy
	h.ClockReason = "notice window"
	f.holds.setLive(runID, []model.LiveHold{h})
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Held(t.Context(), h.HeldNotice); err != nil {
		t.Fatal(err)
	}
	again := heldEvent(t, db)
	if first.ID != again.ID || !bytes.Equal(first.Data, again.Data) {
		t.Fatal("late offer rewrote or duplicated the initial observation", first, again)
	}
	endHoldAction(t, f, h, "expired")
	assertLateOfferSaved(t, db, h)
}

func assertLateOfferSaved(t *testing.T, db *store.Store, h model.LiveHold) {
	t.Helper()
	r, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	record, err := db.HoldRecord(t.Context(), stateport.HoldAction{RunID: runID, NodeID: h.NodeID, PodUID: h.PodUID, Cycle: &stateport.AssistCycleChange{NativeUID: r.Origin.NativeUID(), Generation: h.Generation}})
	if err != nil || !record.OfferedAt.Equal(h.OfferedAt) {
		t.Fatal("late offer was not saved in the hold record", record, err)
	}
	page, err := db.Events(t.Context(), stateport.EventFilter{RunIDs: []string{runID}, Kinds: []model.EventKind{model.EventRunHoldEnded}, InitialHistory: true, Limit: 20})
	if err != nil || len(page.Events) != 1 {
		t.Fatal(page, err)
	}
	var end model.HoldEnd
	if err := json.Unmarshal(page.Events[0].Data, &end); err != nil || !end.OfferedAt.Equal(h.OfferedAt) || !end.HeldSince.Equal(h.HeldSince) {
		t.Fatal("hold end lost the confirmed clocks", end, err)
	}
}
