package service_test

import (
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"testing"
)

func TestRVHoldRecordCapacityKeepsInspection(t *testing.T) {
	f, db, h := observationHoldFixture(t)
	r, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	q := stateport.HoldAction{RunID: r.ID, Kind: "cycle", Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Argv: []string{"true"}, TimeoutS: 60, Cycle: &stateport.AssistCycleChange{NativeUID: r.Origin.NativeUID(), Generation: h.Generation, Operation: "exec"}}
	for i := range 4097 {
		r, err = db.Run(t.Context(), runID)
		if err != nil {
			t.Fatal(err)
		}
		q.Revision = r.Revision
		if err = db.Assist(t.Context(), stateport.Action{Actor: "repairer"}, q); err != nil {
			t.Fatal(err)
		}
		if i >= 4095 {
			record, err := db.HoldRecord(t.Context(), q)
			if err != nil || record.ExecCount != i+1 {
				t.Fatalf("generation count at %d: %+v, %v", i+1, record, err)
			}
		}
	}
	checkBusyHoldInspection(t, f)
	h.State = "expired"
	if err = f.s.ObserveHold(t.Context(), h); err != nil {
		t.Errorf("expired hold could not record its end: %v", err)
	}
}

func checkBusyHoldInspection(t *testing.T, f *fixture) {
	t.Helper()
	call, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID})
	got, err := execute(t.Context(), call, err)
	if err != nil {
		t.Errorf("run_get failed after 4097 valid audit rows: %v", err)
	} else if len(got.AssistCycles) != 1 || got.AssistCycles[0].ExecCount != 4097 {
		t.Fatal("cycle facts were truncated", got.AssistCycles)
	}
	listing, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
	if _, err = execute(t.Context(), listing, err); err != nil {
		t.Errorf("run_hold_list failed after 4097 valid audit rows: %v", err)
	}
}
