package stateport

import (
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
	"reflect"
	"testing"
	"time"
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

func TestAssistStatsResumeVerdictsAndTiming(t *testing.T) {
	for _, status := range []stepmodel.RunStatus{stepmodel.RunPassed, stepmodel.RunFailed, stepmodel.RunRunning, stepmodel.RunCancelled} {
		f := savedStatsEvidence()
		f.Audits[0].HeldSince = f.Run.StartedAt.Add(30 * time.Minute)
		f.Run.Status = status
		c, _ := aggregateStats(t, []AssistStatsRun{f})
		if c.Resumes != 1 || c.HoldToResumeSamples != 1 || c.HoldToResumeSeconds == nil || *c.HoldToResumeSeconds != 1200 || (c.ResumedPassedRuns == 1) != (status == stepmodel.RunPassed) {
			t.Fatal(c)
		}
	}
}
func TestAssistStatsResumeTimingUnknown(t *testing.T) {
	for _, change := range []func(*AssistStatsRun){
		func(f *AssistStatsRun) { f.Audits[0].Cycle.Generation++ },
		func(f *AssistStatsRun) { f.Audits[0].Cycle.NativeUID = "other" },
		func(f *AssistStatsRun) { f.Audits[0].PodUID = "other" },
		func(f *AssistStatsRun) { f.Audits[0].HeldSince = time.Time{} },
		func(f *AssistStatsRun) { f.Audits[0].HeldSince = f.Audits[0].At.Add(time.Second) },
	} {
		f := savedStatsEvidence()
		f.Audits[0].HeldSince = f.Run.StartedAt.Add(30 * time.Minute)
		change(&f)
		c, _ := aggregateStats(t, []AssistStatsRun{f})
		if c.Resumes != 1 || c.HoldToResumeUnknown != 1 || c.HoldToResumeSamples != 0 || c.HoldToResumeSeconds != nil {
			t.Fatal(c)
		}
	}
}
func TestAssistStatsUnrecordedOffersAreNotUnarmed(t *testing.T) {
	f := savedStatsEvidence()
	f.Cycles, f.Nodes, f.Audits = nil, nil, nil
	f.Run.Admission.Plan.Entries = []admissioncontract.PlanEntry{{Path: "armed", HoldArmed: true}, {Path: "unarmed", HoldRefusal: "reads a secret"}}
	f.Run.Steps = []stepmodel.RunStep{{Path: "armed", Status: stepmodel.StepFailed}, {Path: "unarmed", Status: stepmodel.StepFailed}}
	c, _ := aggregateStats(t, []AssistStatsRun{f})
	if c.HoldsNotOffered != 1 || c.FailedStepsWithoutRecordedHold != 1 || c.HoldsOffered != 0 || c.ExpiredHolds != 0 || len(c.NotOfferedReasons) != 1 || c.NotOfferedReasons[0].Reason != "not armed: reads a secret" {
		t.Fatal("unknown offer claimed unarmed or expired", c)
	}
}

func TestAssistStatsIncrementalMedians(t *testing.T) {
	var facts []AssistStatsRun
	for i := range 2102 {
		f := savedStatsEvidence()
		f.Run.Repo = []string{"origin/team/a", "origin/team/b"}[i%2]
		f.Nodes[0].StartedAt = new(f.Run.StartedAt.Add(time.Duration(i) * time.Second))
		f.Cycles[0].StartedAt = f.Nodes[0].StartedAt.Add(time.Minute)
		f.Audits[0].HeldSince = *f.Nodes[0].StartedAt
		f.Audits[0].At = f.Cycles[0].StartedAt.Add(time.Minute)
		facts = append(facts, f)
	}
	var paged AssistStatsAccumulator
	for start := 0; start < len(facts); start += 128 {
		end := min(start+128, len(facts))
		if _, err := paged.Add(t.Context(), facts[start:end]); err != nil {
			t.Fatal(err)
		}
	}
	got, repos := paged.Result()
	want, wantRepos := aggregateStats(t, facts)
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(repos, wantRepos) || got.HoldToResumeSeconds == nil || *got.HoldToResumeSeconds != 120 {
		t.Fatal("pages averaged medians or lost samples", got, repos)
	}
}
