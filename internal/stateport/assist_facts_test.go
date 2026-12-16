package stateport

import (
	"testing"
	"time"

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

func TestStatsResumeAvoidedAndSuccessfulAreSeparate(t *testing.T) {
	for _, outcome := range []string{"passed", "failed", "open", "expired"} {
		t.Run(outcome, func(t *testing.T) {
			f := savedStatsEvidence()
			f.Run.Status = stepmodel.RunFailed
			f.Cycles[0].Outcome = outcome
			got, repos := aggregateStats(t, []AssistStatsRun{f})
			avoided, successful := 0, 0
			if outcome == "passed" || outcome == "failed" {
				avoided = 1
			}
			if outcome == "passed" {
				successful = 1
			}
			for _, counts := range []model.AssistStatsCounts{got, repos[0].AssistStatsCounts} {
				values := velocityJSON(t, counts)
				if counts.Resumes != 1 || counts.StepsContinued != avoided || values["successful_continuations"] != float64(successful) {
					t.Fatal("avoided and successful continuations were conflated", outcome, values)
				}
			}
		})
	}
}

func TestStatsResumeTerminalStartAndPassingSubset(t *testing.T) {
	for _, status := range []stepmodel.RunStatus{stepmodel.RunRunning, stepmodel.RunFailed, stepmodel.RunCancelled, stepmodel.RunPassed} {
		for _, started := range []bool{false, true} {
			checkTerminalStatsSubset(t, status, started)
		}
	}
}

func checkTerminalStatsSubset(t *testing.T, status stepmodel.RunStatus, started bool) {
	t.Helper()
	f := savedStatsEvidence()
	f.Cycles, f.Audits, f.Nodes = nil, nil, nil
	f.Run.Origin.ResumedFrom, f.Run.Origin.ResumeUID = "prior", "native"
	f.Run.Status = status
	var at *time.Time
	avoided, successful := 0, 0
	if started {
		at = new(f.Run.CreatedAt.Add(time.Minute))
		avoided = 1
	}
	if started && status == stepmodel.RunPassed {
		successful = 1
	}
	f.Run.Steps = []stepmodel.RunStep{executedResumeStep(at)}
	got, repos := aggregateStats(t, []AssistStatsRun{f})
	for _, counts := range []model.AssistStatsCounts{got, repos[0].AssistStatsCounts} {
		values := velocityJSON(t, counts)
		if counts.Resumes != 1 || counts.StepsContinued != avoided || values["successful_continuations"] != float64(successful) {
			t.Fatal("start and success facts were conflated", status, started, values)
		}
	}
}
