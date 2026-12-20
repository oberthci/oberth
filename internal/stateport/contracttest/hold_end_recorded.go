package contracttest

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

type endRecordReader interface {
	HoldEndRecorded(context.Context, stateport.HoldEndQuery) (bool, error)
}

func checkResumeIntent(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	p := f.Port.(endRecordReader)
	q := cycleIntent(r, "build", 1)
	q.Argv, q.TimeoutS = nil, 0
	for _, operation := range []string{"reserve", "pickup", "resume_refused", "resume"} {
		q.Cycle.Operation = operation
		writeCycle(t, f, "operator", q)
		resumed, err := p.HoldEndRecorded(t.Context(), holdEndQuery(q))
		mustRun(t, err)
		if resumed != (operation == "resume") {
			t.Fatal("resume intent inferred from a different action", operation, resumed)
		}
	}
	checkEndRecordIdentity(t, p, q)
	checkEndRecordScopes(t, p, q, false)
	checkAdditionalEndRecords(t, f, p, q)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := p.HoldEndRecorded(ctx, holdEndQuery(q)); err == nil {
		t.Fatal("end intent read ignored cancellation")
	}
}

func checkEndRecordIdentity(t *testing.T, p endRecordReader, q stateport.HoldAction) {
	t.Helper()
	for _, identity := range []string{"run", "node", "pod", "workflow", "generation", "restart", "invalid generation"} {
		other := holdEndQuery(q)
		switch identity {
		case "run":
			other.RunID += "-other"
		case "node":
			other.NodeID += "-other"
		case "pod":
			other.PodUID += "-other"
		case "workflow":
			other.NativeUID += "-other"
		case "generation":
			other.Generation++
		case "invalid generation":
			other.Generation = -1
		case "restart":
			other.RestartCount++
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
	if recorded, err := p.HoldEndRecorded(t.Context(), holdEndQuery(q)); err != nil || !recorded {
		t.Fatal("release intent lost its attempt", recorded, err)
	}
	checkEndRecordIdentity(t, p, q)
	checkEndRecordScopes(t, p, q, true)
	q.Cycle.Generation, q.Cycle.RestartCount = 3, 1
	q.Cycle.Operation = "reserve"
	q.Category = ""
	writeCycle(t, f, "operator", q)
	q.Cycle.Operation = "resume_refused"
	writeCycle(t, f, "operator", q)
	if recorded, err := p.HoldEndRecorded(t.Context(), holdEndQuery(q)); err != nil || recorded {
		t.Fatal("refusal was mistaken for a new-restart resume", recorded, err)
	}
	q.Cycle.Operation = "resume"
	writeCycle(t, f, "operator", q)
	if recorded, err := p.HoldEndRecorded(t.Context(), holdEndQuery(q)); err != nil || !recorded {
		t.Fatal("new restart's own resume was not recorded", recorded, err)
	}
	checkEndRecordIdentity(t, p, q)
}

func holdEndQuery(q stateport.HoldAction) stateport.HoldEndQuery {
	return stateport.HoldEndQuery{
		RunID: q.RunID, NodeID: q.NodeID, PodUID: q.PodUID, NativeUID: q.Cycle.NativeUID,
		Generation: q.Cycle.Generation, RestartCount: q.Cycle.RestartCount,
	}
}

func checkEndRecordScopes(t *testing.T, p endRecordReader, action stateport.HoldAction, isRelease bool) {
	t.Helper()
	q := holdEndQuery(action)
	q.ResumeObserved = true
	recorded, err := p.HoldEndRecorded(t.Context(), q)
	mustRun(t, err)
	if recorded != isRelease {
		t.Fatal("release-only read matched the wrong operation", action.Cycle.Operation, recorded)
	}
	q.Generation, q.ResumeObserved = 0, false
	recorded, err = p.HoldEndRecorded(t.Context(), q)
	if err != nil || !recorded {
		t.Fatal("end intent was lost without an observed generation", recorded, err)
	}
	q.RestartCount++
	recorded, err = p.HoldEndRecorded(t.Context(), q)
	if err != nil || recorded {
		t.Fatal("end intent crossed restarts without an observed generation", recorded, err)
	}
}

func checkCompletedResume(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	for i, outcome := range []string{"passed", "failed", "passed without resume"} {
		q := cycleIntent(r, "build", int64(i+1))
		q.Argv, q.TimeoutS, q.Cycle.Operation = nil, 0, "reserve"
		q.Cycle.RestartCount = 1
		writeCycle(t, f, "operator", q)
		if outcome != "passed without resume" {
			q.Cycle.Operation = "resume"
			writeCycle(t, f, "operator", q)
		}
		finish := outcome
		if outcome == "passed without resume" {
			finish = "passed"
		}
		writeCycle(t, f, "native", cycleResult(q, finish))

		end := holdEndQuery(q)
		end.ResumeObserved = true
		recorded, err := f.Port.(endRecordReader).HoldEndRecorded(t.Context(), end)
		mustRun(t, err)
		if recorded != (outcome == "passed") {
			t.Fatalf("%s: end recorded = %t", outcome, recorded)
		}
		end.RestartCount = 0
		recorded, err = f.Port.(endRecordReader).HoldEndRecorded(t.Context(), end)
		mustRun(t, err)
		if recorded {
			t.Fatalf("%s: end evidence crossed restarts", outcome)
		}
	}
}
