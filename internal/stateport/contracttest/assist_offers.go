package contracttest

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func checkNativeOffers(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	q := cycleIntent(r, "build", 1)
	q.Kind, q.Cycle.Operation, q.Argv, q.TimeoutS = "offer", "offer", nil, 0
	checkOfferFences(t, f, r, q)
	before := r.Clone()
	r = writeCycle(t, f, "", q)
	if !reflect.DeepEqual(before, r) {
		t.Fatal("offer mutated run or cycles", r)
	}
	checkOfferReplay(t, f, r, q)
	q.Cycle.Outcome = "expired"
	r = writeCycle(t, f, "", q)
	if !reflect.DeepEqual(before, r) {
		t.Fatal("terminal receipt mutated run", r)
	}
	checkOfferReplay(t, f, r, q)
	assertOfferAudits(t, f, 2)
	// A later actual pickup still opens a cycle for the same identity.
	pickup := cycleIntent(r, "build", 1)
	pickup.Cycle.Operation, pickup.Argv, pickup.TimeoutS = "pickup", nil, 0
	r = writeCycle(t, f, "reader", pickup)
	if len(r.Assistance.Cycles) != 1 || r.Assistance.Count != 0 {
		t.Fatal("pickup lost its cycle", r.Assistance)
	}
	checkLateOfferAfterCancellation(t, f, r, q)
}

func assertOfferAudits(t *testing.T, f RunFixture, want int) {
	t.Helper()
	count := 0
	for _, row := range f.Audit(t) {
		if row.Action != "run.assist" {
			continue
		}
		var a stateport.HoldAudit
		mustRun(t, json.Unmarshal([]byte(row.Details), &a))
		if a.Kind != "offer" {
			continue
		}
		count++
		if row.Actor != "" || a.Cycle == nil || a.Cycle.Operation != "offer" {
			t.Fatal("receipt gained actor or lost identity", row)
		}
	}
	if count != want {
		t.Fatal("offer audit count", count, want)
	}
}

func checkOfferReplay(t *testing.T, f RunFixture, r stateport.Run, q stateport.HoldAction) {
	t.Helper()
	before := f.Audit(t)
	after := writeCycle(t, f, "", q)
	if !reflect.DeepEqual(r, after) || !reflect.DeepEqual(before, f.Audit(t)) {
		t.Fatal("polling repeated a native offer write or changed terminal history")
	}
}

func checkLateOfferAfterCancellation(t *testing.T, f RunFixture, r stateport.Run, q stateport.HoldAction) {
	t.Helper()
	_, err := f.Port.Cancel(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunCancellation{ID: r.ID, Revision: r.Revision})
	mustRun(t, err)
	r, err = f.Port.Run(t.Context(), r.ID)
	mustRun(t, err)
	mustRun(t, f.Port.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunCancelled}))
	r, err = f.Port.Run(t.Context(), r.ID)
	mustRun(t, err)
	before := r.Clone()
	q.Cycle.Generation, q.Cycle.Outcome = 3, ""
	r = writeCycle(t, f, "", q)
	if !reflect.DeepEqual(before, r) {
		t.Fatal("late offer changed terminal state", r)
	}
	checkOfferReplay(t, f, r, q)
	assertOfferAudits(t, f, 3)
}

func checkOfferFences(t *testing.T, f RunFixture, r stateport.Run, q stateport.HoldAction) {
	t.Helper()
	before := f.Audit(t)
	for _, change := range []func(*stateport.HoldAction){
		func(v *stateport.HoldAction) { v.Kind = "cycle" },
		func(v *stateport.HoldAction) { v.Revision-- },
		func(v *stateport.HoldAction) { v.Cycle.NativeUID = "foreign" },
		func(v *stateport.HoldAction) { v.Step = "unadmitted" },
		func(v *stateport.HoldAction) { v.PodUID = "" },
		func(v *stateport.HoldAction) { v.Cycle.Generation = 0 },
		func(v *stateport.HoldAction) { v.Cycle.Outcome = "passed" },
		func(v *stateport.HoldAction) { v.Note = "private note" },
		func(v *stateport.HoldAction) { v.Argv = []string{"private command"} },
	} {
		v := q
		c := *q.Cycle
		v.Cycle = &c
		change(&v)
		if err := moving(t, f).Assist(t.Context(), stateport.Action{}, v); err == nil {
			t.Fatal("invalid offer accepted", v)
		}
	}
	if err := moving(t, f).Assist(t.Context(), stateport.Action{Actor: "reader"}, q); err == nil {
		t.Fatal("offer acquired an actor")
	}
	after, err := f.Port.Run(t.Context(), r.ID)
	mustRun(t, err)
	if !reflect.DeepEqual(r, after) || !reflect.DeepEqual(before, f.Audit(t)) {
		t.Fatal("refused offer changed durable state")
	}
}
