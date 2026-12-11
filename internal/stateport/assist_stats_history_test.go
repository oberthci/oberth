package stateport

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestFromStepSavingsUseHeldHistory(t *testing.T) {
	f := savedStatsEvidence()
	held := f.Nodes[0]
	held.Status = stepmodel.StepFailed
	f.Nodes[0] = NextNodeAttempt(held, 2, 1)
	f.Nodes[0].PodUID = "fresh-pod"
	f.Nodes[0].StartedAt = new(f.Cycles[0].StartedAt.Add(time.Minute))
	f.Audits[0].FromStep = "gen"
	got, _ := aggregateStats(t, []AssistStatsRun{f})
	if got.TimeSavedUnknown != 0 || got.TimeSavedResumes != 1 || got.TimeSavedSeconds == nil || *got.TimeSavedSeconds != 1800 || got.ResumesByFromStep["gen"] != 1 {
		t.Fatal("upstream retry lost original held-attempt savings", got)
	}
}
