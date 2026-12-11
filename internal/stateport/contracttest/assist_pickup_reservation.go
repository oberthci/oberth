package contracttest

import (
	"reflect"
	"testing"
)

func checkPickupAfterReserve(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	q := cycleIntent(r, "build", 1)
	q.Cycle.Operation, q.Argv, q.TimeoutS = "reserve", nil, 0
	r = writeCycle(t, f, "reserver", q)
	if r.Assistance.Count != 0 || len(r.Assistance.Cycles) != 1 || r.Assistance.Cycles[0].Actor != "" {
		t.Fatal("reservation was attributed before pickup", r.Assistance)
	}
	reserved := r.Assistance.Cycles[0]
	q.Cycle.Operation = "resume_refused"
	r = writeCycle(t, f, "reserver", q)
	before := f.Audit(t)
	q.Cycle.Operation = "pickup"
	r = writeCycle(t, f, "reader", q)
	if r.Assistance.Count != 1 || len(r.Assistance.Cycles) != 1 || r.Assistance.Cycles[0].Actor != "reader" {
		t.Fatal("pickup did not attribute the existing reservation", r.Assistance)
	}
	if r.Assistance.Cycles[0].Sequence != reserved.Sequence || r.Assistance.Cycles[0].StartedAt != reserved.StartedAt || len(f.Audit(t)) != len(before)+1 {
		t.Fatal("pickup replaced the reserved cycle or lost audit", r.Assistance)
	}
	before = f.Audit(t)
	after := writeCycle(t, f, "other-reader", q)
	if !reflect.DeepEqual(r, after) || !reflect.DeepEqual(before, f.Audit(t)) {
		t.Fatal("repeat pickup changed the reserved cycle or audit", after.Assistance)
	}
}

func checkPickupClosedReservation(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	q := cycleIntent(r, "build", 1)
	q.Cycle.Operation, q.Argv, q.TimeoutS = "reserve", nil, 0
	writeCycle(t, f, "reserver", q)
	r = writeCycle(t, f, "native", cycleResult(q, "expired"))
	before := f.Audit(t)
	q.Cycle.Operation = "pickup"
	after := writeCycle(t, f, "reader", q)
	if !reflect.DeepEqual(r, after) || !reflect.DeepEqual(before, f.Audit(t)) {
		t.Fatal("late pickup changed a closed reservation", after.Assistance)
	}
}
