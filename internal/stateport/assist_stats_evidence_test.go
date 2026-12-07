package stateport

import (
	"reflect"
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
				assertSingleSavedMethod(t, c, "helper outcome")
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

func TestAssistStatsUnknownSavingsReasons(t *testing.T) {
	for _, tc := range []struct {
		reason string
		change func(*AssistStatsRun)
	}{
		{"hold cycle identity unmatched", func(f *AssistStatsRun) { f.Audits[0].Cycle.Generation++ }},
		{"hold cycle identity unmatched", func(f *AssistStatsRun) { f.Audits[0].Cycle.NativeUID = "other-workflow" }},
		{"hold cycle identity unmatched", func(f *AssistStatsRun) { f.Audits[0].PodUID = "other-pod" }},
		{"hold outcome expired", func(f *AssistStatsRun) { f.Cycles[0].Outcome = "expired" }},
		{"hold outcome abandoned", func(f *AssistStatsRun) { f.Cycles[0].Outcome = "abandoned" }},
		{"hold generation advanced", func(f *AssistStatsRun) {
			f.Cycles[0].Outcome, f.Cycles[0].Cause = "unknown", "generation_advanced"
		}},
		{"run start missing", func(f *AssistStatsRun) { f.Run.StartedAt = nil }},
		{"held attempt missing", func(f *AssistStatsRun) { f.Nodes = nil }},
		{"held attempt identity changed", func(f *AssistStatsRun) { f.Nodes[0].PodUID = "other-pod" }},
		{"held attempt identity changed", func(f *AssistStatsRun) { f.Nodes[0].Path = "other-step" }},
		{"held Pod replaced", func(f *AssistStatsRun) { f.Nodes[0].PodReplaced = true }},
		{"held attempt start missing", func(f *AssistStatsRun) { f.Nodes[0].StartedAt = nil }},
		{"held attempt started before run", func(f *AssistStatsRun) { f.Nodes[0].StartedAt = new(f.Run.StartedAt.Add(-time.Second)) }},
		{"held attempt started after hold", func(f *AssistStatsRun) { f.Nodes[0].StartedAt = new(f.Cycles[0].StartedAt.Add(time.Second)) }},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			f := savedStatsEvidence()
			tc.change(&f)
			got, repos := AggregateAssistStats([]AssistStatsRun{f})
			want := []model.AssistReasonCount{{Reason: tc.reason, Count: 1}}
			if got.TimeSavedUnknown != 1 || got.TimeSavedResumes != 0 || got.TimeSavedSeconds != nil || !reflect.DeepEqual(got.TimeSavedUnknownReasons, want) || !reflect.DeepEqual(repos[0].TimeSavedUnknownReasons, want) {
				t.Fatal("unknown savings lost their cause", got, repos)
			}
			if len("  "+tc.reason+": 1000") > 40 {
				t.Fatal("reason line exceeds 40 characters", tc.reason)
			}
		})
	}
}

func TestAssistStatsPassedRunWithoutHelperOutcome(t *testing.T) {
	for _, outcome := range []string{"", "open", "unknown", "lost"} {
		t.Run(outcome, func(t *testing.T) {
			f := savedStatsEvidence()
			f.Cycles[0].Outcome = outcome
			got, repos := AggregateAssistStats([]AssistStatsRun{f})
			if got.TimeSavedResumes != 1 || got.TimeSavedUnknown != 0 || got.TimeSavedSeconds == nil || *got.TimeSavedSeconds != 1800 || len(repos) != 1 || !reflect.DeepEqual(got, repos[0].AssistStatsCounts) {
				t.Fatal("passed run without helper outcome lost estimate", got, repos)
			}
			if !reflect.DeepEqual(got.TimeSavedMethods, []model.AssistReasonCount{{Reason: "run verdict", Count: 1}}) {
				t.Fatal("fallback method missing", got)
			}
		})
	}
}

func TestAssistStatsIncrementalMedians(t *testing.T) {
	var facts []AssistStatsRun
	for i := range 2102 {
		f := savedStatsEvidence()
		f.Run.Repo = []string{"origin/team/a", "origin/team/b"}[i%2]
		f.Nodes[0].StartedAt = new(f.Run.StartedAt.Add(time.Duration(i) * time.Second))
		f.Cycles[0].StartedAt = f.Nodes[0].StartedAt.Add(time.Minute)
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
	want, wantRepos := AggregateAssistStats(facts)
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(repos, wantRepos) || got.MedianTimeSavedSeconds == nil || *got.MedianTimeSavedSeconds != 1050.5 || got.HoldToResumeSeconds == nil || *got.HoldToResumeSeconds != 60 {
		t.Fatal("pages averaged medians or lost samples", got, repos)
	}
}

func assertSingleSavedMethod(t *testing.T, c model.AssistStatsCounts, method string) {
	t.Helper()
	if !reflect.DeepEqual(c.TimeSavedMethods, []model.AssistReasonCount{{Reason: method, Count: 1}}) {
		t.Fatal("time saved method lost", c)
	}
}
