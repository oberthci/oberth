package contracttest

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func checkResumeIntent(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	p := f.Port.(interface {
		HoldResumed(context.Context, stateport.HoldAction) (bool, error)
	})
	q := cycleIntent(r, "build", 1)
	q.Argv, q.TimeoutS = nil, 0
	for _, operation := range []string{"reserve", "pickup", "resume_refused", "resume"} {
		q.Cycle.Operation = operation
		writeCycle(t, f, "operator", q)
		resumed, err := p.HoldResumed(t.Context(), q)
		mustRun(t, err)
		if resumed != (operation == "resume") {
			t.Fatal("resume intent inferred from a different action", operation, resumed)
		}
	}
	for _, identity := range []string{"run", "node", "pod", "workflow", "generation"} {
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
		}
		resumed, err := p.HoldResumed(t.Context(), other)
		mustRun(t, err)
		if resumed {
			t.Fatal("resume intent crossed identity", identity)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := p.HoldResumed(ctx, q); err == nil {
		t.Fatal("resume intent read ignored cancellation")
	}
}
