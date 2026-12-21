package service_test

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestPatchOnlyHoldSurvivesAuditAndEnd(t *testing.T) {
	for _, patchOnly := range []bool{false, true} {
		t.Run(map[bool]string{false: "regular", true: "patch-only"}[patchOnly], func(t *testing.T) {
			checkPatchOnlyHoldRecord(t, patchOnly)
		})
	}
}

func checkPatchOnlyHoldRecord(t *testing.T, patchOnly bool) {
	t.Helper()
	f, db, h := observationHoldFixture(t)
	h.PatchOnly = patchOnly
	f.holds.setLive(runID, []model.LiveHold{h})
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	r, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	q := stateport.HoldAction{RunID: runID, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Cycle: &stateport.AssistCycleChange{NativeUID: r.Origin.NativeUID(), Generation: h.Generation}}
	record, err := db.HoldRecord(t.Context(), q)
	if err != nil {
		t.Fatalf("record patch_only=%t want=%t err=%v", record.PatchOnly, patchOnly, err)
	}
	equalHoldGaps(t, record.PatchOnly, patchOnly)
	call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
	live, err := execute(t.Context(), call, err)
	if err != nil || len(live.Holds) != 1 {
		t.Fatal(live, err)
	}
	equalHoldGaps(t, live.Holds[0].PatchOnly, patchOnly)
	h.State, h.ClockReason = "expired", "notice window"
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	page, err := db.Events(t.Context(), stateport.EventFilter{RunIDs: []string{runID}, Kinds: []model.EventKind{model.EventRunHoldEnded}, InitialHistory: true, Limit: 20})
	if err != nil || len(page.Events) != 1 {
		t.Fatal(page, err)
	}
	var end model.HoldEnd
	if err = json.Unmarshal(page.Events[0].Data, &end); err != nil {
		t.Fatalf("end patch_only=%t want=%t err=%v", end.PatchOnly, patchOnly, err)
	}
	equalHoldGaps(t, end.PatchOnly, patchOnly)
}
