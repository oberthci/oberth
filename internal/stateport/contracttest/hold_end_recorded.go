package contracttest

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

type endRecordReader interface {
	HoldEndRecorded(context.Context, stateport.HoldAction) (bool, error)
}

func checkResumeIntent(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	p := f.Port.(endRecordReader)
	q := cycleIntent(r, "build", 1)
	q.Argv, q.TimeoutS = nil, 0
	for _, operation := range []string{"reserve", "pickup", "resume_refused", "resume"} {
		q.Cycle.Operation = operation
		writeCycle(t, f, "operator", q)
		resumed, err := p.HoldEndRecorded(t.Context(), q)
		mustRun(t, err)
		if resumed != (operation == "resume") {
			t.Fatal("resume intent inferred from a different action", operation, resumed)
		}
	}
	checkEndRecordIdentity(t, p, q)
	checkAdditionalEndRecords(t, f, p, q)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := p.HoldEndRecorded(ctx, q); err == nil {
		t.Fatal("end intent read ignored cancellation")
	}
}

func checkEndRecordIdentity(t *testing.T, p endRecordReader, q stateport.HoldAction) {
	t.Helper()
	for _, identity := range []string{"run", "node", "pod", "workflow", "generation", "unknown generation", "restart"} {
		other := q
		change := *q.Cycle
		other.Cycle = &change
		switch identity {
		case "run":
			other.RunID += "-other"
		case "node":
			other.NodeID += "-other"
		case "pod":
			other.PodUID += "-other"
		case "workflow":
			change.NativeUID += "-other"
		case "generation":
			change.Generation++
		case "unknown generation":
			change.Generation = 0
		case "restart":
			change.RestartCount++
		}
		resumed, err := p.HoldEndRecorded(t.Context(), other)
		mustRun(t, err)
		if resumed {
			t.Fatal("resume intent crossed identity", identity)
		}
	}
}

func checkAdditionalEndRecords(t *testing.T, f RunFixture, p endRecordReader, q stateport.HoldAction) {
	t.Helper()
	change := *q.Cycle
	q.Cycle = &change
	q.Cycle.Generation = 2
	q.Cycle.Operation = "reserve"
	writeCycle(t, f, "operator", q)
	q.Cycle.Operation, q.Category = "abandon", "other"
	writeCycle(t, f, "operator", q)
	if recorded, err := p.HoldEndRecorded(t.Context(), q); err != nil || !recorded {
		t.Fatal("release intent lost its attempt", recorded, err)
	}
	checkEndRecordIdentity(t, p, q)
	q.Cycle.Generation, q.Cycle.RestartCount = 3, 1
	q.Cycle.Operation = "reserve"
	q.Category = ""
	writeCycle(t, f, "operator", q)
	q.Cycle.Operation = "resume_refused"
	writeCycle(t, f, "operator", q)
	if recorded, err := p.HoldEndRecorded(t.Context(), q); err != nil || recorded {
		t.Fatal("refusal was mistaken for a new-restart resume", recorded, err)
	}
	q.Cycle.Operation = "resume"
	writeCycle(t, f, "operator", q)
	if recorded, err := p.HoldEndRecorded(t.Context(), q); err != nil || !recorded {
		t.Fatal("new restart's own resume was not recorded", recorded, err)
	}
	checkEndRecordIdentity(t, p, q)
}
