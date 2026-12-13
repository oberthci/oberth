package stateport

import (
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPatchFactsPickupIncludesExecPatchAndResume(t *testing.T) {
	for _, operation := range []string{"pickup", "exec", "checkpoint", "resume", "reserve", "refused"} {
		t.Run(operation, func(t *testing.T) {
			f := savedStatsEvidence()
			f.Audits[0].Cycle.Operation = operation
			if operation == "checkpoint" {
				f.Audits[0].Cycle.Patch = &model.AssistPatch{State: "sealed"}
			}
			if operation == "refused" {
				f.Audits[0].RefusalReason = "hold changed"
			}
			f.Cycles[0].Actor = ""
			got, _ := aggregateStats(t, []AssistStatsRun{f})
			want := 0
			if operation != "reserve" && operation != "refused" {
				want = 1
			}
			if got.HoldsOffered != 1 || got.HoldsPickedUp != want || got.HoldsNotPickedUp != 1-want {
				t.Fatal(operation, got)
			}
		})
	}
}

func TestPatchFactsFailedResumeDidNotSaveRerun(t *testing.T) {
	for _, outcome := range []string{"passed", "failed", "open", "expired"} {
		t.Run(outcome, func(t *testing.T) {
			f := savedStatsEvidence()
			f.Run.Status = stepmodel.RunFailed
			f.Cycles[0].Outcome = outcome
			got, _ := aggregateStats(t, []AssistStatsRun{f})
			want := 0
			if outcome == "passed" {
				want = 1
			}
			if got.Resumes != 1 || got.RerunsAvoided != want {
				t.Fatal("resume intent differs from saved rerun", outcome, got)
			}
		})
	}
}
