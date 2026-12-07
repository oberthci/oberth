package contracttest

import (
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func checkClosedCycleReadiness(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	r = writeCycle(t, f, "fixer", cycleIntent(r, "build", 1))
	r = writeCycle(t, f, "observer", cycleResult(cycleIntent(r, "build", 1), "abandoned"))
	for _, operation := range []string{"exec", "reserve", "resume", "checkpoint", "abandon"} {
		q := cycleIntent(r, "build", 1)
		q.Cycle.Operation = operation
		if operation != "exec" {
			q.Argv, q.TimeoutS = nil, 0
		}
		if operation == "checkpoint" {
			q.Cycle.Cause = "exec_failed"
		}
		err := moving(t, f).Assist(t.Context(), stateport.Action{Actor: "fixer"}, q)
		p := publicerr.Classify(err)
		if err == nil || p.Code() != publicerr.Conflict || p.Reason() != "hold cycle closed" || p.Remedy() != model.HoldGoneRemedy {
			t.Fatal("closed cycle action disagrees with readiness", operation, err)
		}
		after, err := f.Port.Run(t.Context(), r.ID)
		mustRun(t, err)
		if after.Revision != r.Revision || after.Assistance.Count != r.Assistance.Count || after.Assistance.Cycles[0].Outcome != "abandoned" {
			t.Fatal("refused closed cycle action mutated the run", operation, after)
		}
	}
}
