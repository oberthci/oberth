package contracttest

import (
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func checkCycleTerminalActions(t *testing.T, factory func(*testing.T) RunFixture) {
	for _, outcome := range []string{"passed", "failed", "abandoned", "expired", "canceled", "lost", "unknown", "cancel_run", "finish_run", "release"} {
		t.Run(outcome, func(t *testing.T) { checkCycleTerminalAction(t, factory(t), outcome) })
	}
}

func checkCycleTerminalAction(t *testing.T, f RunFixture, outcome string) {
	r := assistCycleRun(t, f)
	r = writeCycle(t, f, "fixer", cycleIntent(r, "build", 1))
	q := cycleIntent(r, "build", 1)
	q.Cycle.Operation, q.Argv, q.TimeoutS = "checkpoint", nil, 0
	q.Cycle.Exit, q.Cycle.Cause = new(9), "exec_failed"
	r = writeCycle(t, f, "fixer", q)
	want := outcome
	switch outcome {
	case "cancel_run":
		_, err := f.Port.Cancel(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunCancellation{ID: r.ID, Revision: r.Revision})
		mustRun(t, err)
		want = "canceled"
	case "finish_run":
		mustRun(t, f.Port.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunFailed}))
		want = "unknown"
	case "release":
		q = cycleIntent(r, "build", 1)
		q.Kind, q.Cycle, q.Argv, q.TimeoutS = "abandon", nil, nil, 0
		writeCycle(t, f, "operator", q)
		want = "abandoned"
	default:
		writeCycle(t, f, "observer", cycleResult(cycleIntent(r, "build", 1), outcome))
	}
	r, err := f.Port.Run(t.Context(), r.ID)
	mustRun(t, err)
	if r.Assistance.Count != 1 || r.Assistance.Cycles[0].Outcome != want || r.Assistance.Cycles[0].FinishedAt == nil {
		t.Fatal("terminal action left an open cycle", r.Assistance)
	}
	c := r.Assistance.Cycles[0]
	if (outcome == "cancel_run" || outcome == "finish_run") && (c.Exit != nil || c.Cause != "") {
		t.Fatal("run close retained an exec exit or invented a cause", c)
	}
	requireCycleRefusal(t, f, r, cycleResult(cycleIntent(r, "build", 1), "passed"))
	requireCycleRefusal(t, f, r, cycleIntent(r, "build", 1))
}
