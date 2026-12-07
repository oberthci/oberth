package contracttest

import (
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func checkNativeOffers(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	q := cycleIntent(r, "build", 1)
	q.Cycle.Operation, q.Argv, q.TimeoutS = "offer", nil, 0
	r = writeCycle(t, f, "native", q)
	if len(r.Assistance.Cycles) != 1 || r.Assistance.Count != 0 || r.Assistance.Cycles[0].Actor != "" {
		t.Fatal("observation did not record an unclaimed offer", r.Assistance)
	}
	checkOfferReplay(t, f, r, q)
	// An untouched expiry can be the first report of the next generation.
	q.Cycle.Generation, q.Cycle.Outcome = 2, "expired"
	r = writeCycle(t, f, "native", q)
	if len(r.Assistance.Cycles) != 2 || r.Assistance.Cycles[0].Cause != "generation_advanced" || r.Assistance.Cycles[1].Outcome != "expired" || r.Assistance.Cycles[1].FinishedAt == nil || r.Assistance.Count != 0 {
		t.Fatal("terminal offer lost its cycle or predecessor", r.Assistance)
	}
	checkOfferReplay(t, f, r, q)
	checkLateOfferAfterCancellation(t, f, r, q)
}

func checkOfferReplay(t *testing.T, f RunFixture, r stateport.Run, q stateport.HoldAction) {
	t.Helper()
	before := f.Audit(t)
	after := writeCycle(t, f, "native", q)
	if !reflect.DeepEqual(r, after) || !reflect.DeepEqual(before, f.Audit(t)) {
		t.Fatal("polling repeated a native offer write or changed terminal history")
	}
}

func checkLateOfferAfterCancellation(t *testing.T, f RunFixture, r stateport.Run, q stateport.HoldAction) {
	t.Helper()
	// Cancellation between helper observation and receipt commit must retain
	// the offer without reopening the run or leaving an open terminal cycle.
	_, err := f.Port.Cancel(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunCancellation{ID: r.ID, Revision: r.Revision})
	mustRun(t, err)
	r, err = f.Port.Run(t.Context(), r.ID)
	mustRun(t, err)
	mustRun(t, f.Port.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunCancelled}))
	r, err = f.Port.Run(t.Context(), r.ID)
	mustRun(t, err)
	status := r.Status
	q.Cycle.Generation, q.Cycle.Outcome = 3, ""
	r = writeCycle(t, f, "native", q)
	if r.Status != status || r.Assistance.Count != 0 || len(r.Assistance.Cycles) != 3 || r.Assistance.Cycles[2].Outcome != "canceled" || r.Assistance.Cycles[2].FinishedAt == nil {
		t.Fatal("late offer lost cancellation or stayed open", r)
	}
}
