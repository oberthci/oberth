package stateport

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func savedStatsEvidence() AssistStatsRun {
	at := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	c := model.AssistCycle{NodeID: "build", Step: "build", PodUID: "pod", NativeUID: "native", Generation: 1, StartedAt: at.Add(40 * time.Minute), Outcome: "passed"}
	return AssistStatsRun{
		Run:    Run{RunSummary: stepmodel.RunSummary{ID: "run", Repo: "origin/team/repo", Status: stepmodel.RunPassed, StartedAt: new(at)}, Origin: model.RunOrigin{RunCause: model.RunCause{AssistRequested: true}}},
		Cycles: []model.AssistCycle{c},
		Nodes:  []Node{{NodeID: c.NodeID, Path: c.Step, PodUID: c.PodUID, StartedAt: new(at.Add(30 * time.Minute))}},
		Audits: []AssistStatsAudit{{HoldAudit: HoldAudit{NodeID: c.NodeID, PodUID: c.PodUID, Cycle: &AssistCycleChange{Operation: "resume", NativeUID: c.NativeUID, Generation: c.Generation}}, At: at.Add(50 * time.Minute)}},
	}
}

func TestAssistStatsSavingsRequirePassedRun(t *testing.T) {
	for _, status := range []stepmodel.RunStatus{stepmodel.RunPassed, stepmodel.RunFailed, stepmodel.RunRunning, stepmodel.RunCancelled} {
		t.Run(string(status), func(t *testing.T) {
			f := savedStatsEvidence()
			f.Run.Status = status
			c, _ := AggregateAssistStats([]AssistStatsRun{f})
			if c.Resumes != 1 || c.HoldToResumeSamples != 1 {
				t.Fatal("invalid fixture", c)
			}
			if status == stepmodel.RunPassed {
				if c.TimeSavedResumes != 1 || c.TimeSavedSeconds == nil || *c.TimeSavedSeconds != 1800 {
					t.Fatal(c)
				}
			} else if c.TimeSavedResumes != 0 || c.TimeSavedSeconds != nil || c.MedianTimeSavedSeconds != nil || c.TimeSavedUnknown != 0 {
				t.Fatal("non-passing run credited savings", c)
			}
		})
	}
}

func TestAssistStatsReplacedPodHasUnknownSavings(t *testing.T) {
	f := savedStatsEvidence()
	f.Nodes[0].PodReplaced = true
	c, _ := AggregateAssistStats([]AssistStatsRun{f})
	if c.Resumes != 1 || c.TimeSavedUnknown != 1 || c.TimeSavedResumes != 0 || c.TimeSavedSeconds != nil || c.MedianTimeSavedSeconds != nil {
		t.Fatal("replacement credited savings", c)
	}
}

func TestAssistStatsUnrecordedOffersAreNotUnarmed(t *testing.T) {
	f := savedStatsEvidence()
	f.Cycles, f.Nodes, f.Audits = nil, nil, nil
	f.Run.Admission.Plan.Entries = []admissioncontract.PlanEntry{{Path: "armed", HoldArmed: true}, {Path: "unarmed", HoldRefusal: "reads a secret"}}
	f.Run.Steps = []stepmodel.RunStep{{Path: "armed", Status: stepmodel.StepFailed}, {Path: "unarmed", Status: stepmodel.StepFailed}}
	c, _ := AggregateAssistStats([]AssistStatsRun{f})
	if c.HoldsNotOffered != 1 || c.FailedStepsWithoutRecordedHold != 1 || c.HoldsOffered != 0 || c.ExpiredHolds != 0 || len(c.NotOfferedReasons) != 1 || c.NotOfferedReasons[0].Reason != "not armed: reads a secret" {
		t.Fatal("unknown offer claimed unarmed or expired", c)
	}
}
