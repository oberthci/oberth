package stateport

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestFromStepVelocityUsesHeldHistory(t *testing.T) {
	f := savedStatsEvidence()
	held := f.Nodes[0]
	held.Status = stepmodel.StepFailed
	f.Nodes[0] = NextNodeAttempt(held, 2, 1)
	f.Nodes[0].PodUID = "fresh-pod"
	f.Nodes[0].StartedAt = new(f.Cycles[0].StartedAt.Add(time.Minute))
	f.Audits[0].FromStep = "gen"
	f.Audits[0].HeldSince = f.Run.StartedAt.Add(30 * time.Minute)
	got, _ := aggregateStats(t, []AssistStatsRun{f})
	if got.Resumes != 1 || got.ResumedPassedRuns != 1 || got.StepsContinued != 1 || got.HoldToResumeSamples != 1 || got.HoldToResumeSeconds == nil || *got.HoldToResumeSeconds != 1200 || got.ResumesByFromStep["gen"] != 1 {
		t.Fatal("upstream retry lost held-cycle velocity", got)
	}
}
