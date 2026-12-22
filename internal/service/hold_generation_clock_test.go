package service_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestHoldGenerationClocksPersistIndependently(t *testing.T) {
	f, db, h := endingFixture(t)
	first := h.HeldNotice
	endHoldAction(t, f, h, "resumed, failed")
	f.offset.Store(int64(2 * time.Minute))
	h.Generation++
	h.HeldSince = f.c.Now()
	h.OpenBy = h.HeldSince.Add(5 * time.Minute)
	h.HoldDeadline = h.OpenBy
	f.holds.setLive(runID, []model.LiveHold{h})
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
	live, err := execute(t.Context(), call, err)
	if err != nil || len(live.Holds) != 1 || !live.Holds[0].HeldSince.Equal(h.HeldSince) || !live.Holds[0].OpenBy.Equal(h.OpenBy) {
		t.Fatal(live, err)
	}
	f.offset.Store(int64(3 * time.Minute))
	endHoldAction(t, f, h, "resumed, passed")
	checkGenerationEndClocks(t, db, first, h.HeldNotice)
	stats, err := db.AssistStats(t.Context(), stateport.AssistStatsFilter{RunID: runID, Since: first.HeldSince.Add(-time.Hour), Until: f.c.Now().Add(time.Hour)})
	if err != nil || len(stats.Holds) != 2 {
		t.Fatal(stats, err)
	}
	equalHoldGaps(t, stats.Totals.HoldToResumeSamples, 2)
	if stats.Totals.HoldToResumeSeconds == nil {
		t.Fatal("hold-to-resume median missing")
	}
	// Invented fixture gaps: generation one waited 5 min, generation two 1 min.
	equalHoldGaps(t, *stats.Totals.HoldToResumeSeconds, float64(180))
	for _, row := range stats.Holds {
		want := first.HeldSince
		if row.Generation == h.Generation {
			want = h.HeldSince
		}
		if !row.HeldSince.Equal(want) {
			t.Fatalf("generation %d held_since=%v want=%v", row.Generation, row.HeldSince, want)
		}
	}
}

func checkGenerationEndClocks(t *testing.T, db *store.Store, first, h model.HeldNotice) {
	t.Helper()
	r, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	page, err := db.Events(t.Context(), stateport.EventFilter{RunIDs: []string{runID}, Kinds: []model.EventKind{model.EventRunHoldEnded}, InitialHistory: true, Limit: 20})
	if err != nil || len(page.Events) != 2 {
		t.Fatal(page, err)
	}
	for _, event := range page.Events {
		var end model.HoldEnd
		if err := json.Unmarshal(event.Data, &end); err != nil {
			t.Fatal(err)
		}
		want := first
		if end.Generation == h.Generation {
			want = h
		}
		if !end.HeldSince.Equal(want.HeldSince) || !end.OpenBy.Equal(want.OpenBy) {
			t.Fatalf("generation %d: clock=%v/%v want=%v/%v", end.Generation, end.HeldSince, end.OpenBy, want.HeldSince, want.OpenBy)
		}
		q := stateport.HoldAction{RunID: runID, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Cycle: &stateport.AssistCycleChange{NativeUID: r.Origin.NativeUID(), Generation: end.Generation}}
		record, err := db.HoldRecord(t.Context(), q)
		if err != nil || !record.HeldSince.Equal(want.HeldSince) || !record.OpenBy.Equal(want.OpenBy) {
			t.Fatal(record, err)
		}
	}
}
