package stateport

import (
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestAssistStatsSharedStorageBuckets(t *testing.T) {
	r := Run{RunSummary: stepmodel.RunSummary{ID: "shared", Repo: "origin/team/repo", Status: stepmodel.RunFailed}, Origin: model.RunOrigin{RunCause: model.RunCause{AssistRequested: true}}}
	for _, reason := range []admissioncontract.HoldRefusal{"shared mirror", "shared storage", "reads a secret"} {
		path := string(reason)
		r.Admission.Plan.Entries = append(r.Admission.Plan.Entries, admissioncontract.PlanEntry{Path: path, HoldRefusal: reason})
		r.Steps = append(r.Steps, stepmodel.RunStep{Path: path, Status: stepmodel.StepFailed})
	}
	facts := []AssistStatsRun{{Run: r, Audits: []AssistStatsAudit{
		{HoldAudit: HoldAudit{RefusalReason: "shared mirror"}},
		{HoldAudit: HoldAudit{RefusalReason: "shared storage"}},
		{HoldAudit: HoldAudit{RefusalReason: "native deadline too soon"}},
	}}}
	c, repos := aggregateStats(t, facts)
	want := []model.AssistReasonCount{{Reason: "not armed: reads a secret", Count: 1}, {Reason: "not armed: shared storage", Count: 2}}
	if !reflect.DeepEqual(c.NotOfferedReasons, want) || c.HoldsNotOffered != 3 || c.AssistedFailedRuns != 1 {
		t.Fatal("not-offered buckets changed counts or split shared storage", c)
	}
	want = []model.AssistReasonCount{{Reason: "native deadline too soon", Count: 1}, {Reason: "shared storage", Count: 2}}
	if !reflect.DeepEqual(c.Refusals, want) || len(repos) != 1 || !reflect.DeepEqual(repos[0].AssistStatsCounts, c) {
		t.Fatal("refusal buckets changed counts or split shared storage", c, repos)
	}
}

func TestAssistStatsMissingCycleLeavesResumeDurationsUnknown(t *testing.T) {
	r := Run{RunSummary: stepmodel.RunSummary{ID: "capped", Repo: "origin/team/repo", Status: stepmodel.RunPassed}, Origin: model.RunOrigin{RunCause: model.RunCause{AssistRequested: true}}}
	// An audit can be retained while its cycle falls outside the independent
	// cycle row cap. Absence of the cycle proves neither a zero delay nor savings.
	facts := []AssistStatsRun{{Run: r, Audits: []AssistStatsAudit{{HoldAudit: HoldAudit{NodeID: "build", PodUID: "pod", Cycle: &AssistCycleChange{Operation: "resume", NativeUID: "native", Generation: 1}}}}}}
	c, _ := aggregateStats(t, facts)
	if c.Resumes != 1 || c.HoldToResumeUnknown != 1 {
		t.Fatal("missing cycle lost unknown duration samples", c)
	}
	if c.HoldToResumeSeconds != nil {
		t.Fatal("missing cycle invented a duration", c)
	}
}

func aggregateStats(t *testing.T, runs []AssistStatsRun) (model.AssistStatsCounts, []model.AssistRepoStats) {
	t.Helper()
	var a AssistStatsAccumulator
	if _, err := a.Add(t.Context(), runs); err != nil {
		t.Fatal(err)
	}
	return a.Result()
}

func TestAssistStatsExcludeRecoveredStepsFromFailures(t *testing.T) {
	f := AssistStatsRun{
		Run: Run{
			RunSummary: stepmodel.RunSummary{ID: "repair", Repo: "origin/team/widget", Status: stepmodel.RunRunning,
				Failure: &stepmodel.FailureRecord{Step: "recovered"},
				Steps: []stepmodel.RunStep{
					{Path: "recovered", Status: stepmodel.StepPassed},
					{Path: "recurred", Status: stepmodel.StepFailed},
					{Path: "released", Status: stepmodel.StepFailed},
					{Path: "sibling", Status: stepmodel.StepRunning},
				}},
			Origin: model.RunOrigin{RunCause: model.RunCause{AssistRequested: true}},
		},
		Nodes: []Node{{Path: "recovered", Status: stepmodel.StepFailed}},
		Cycles: []model.AssistCycle{
			{Step: "recovered", Sequence: 1, Outcome: "failed"},
			{Step: "recovered", Sequence: 2, Outcome: "passed"},
			{Step: "recurred", Sequence: 3, Outcome: "passed"},
			{Step: "recurred", Sequence: 4, Outcome: "failed"},
			{Step: "released", Sequence: 5, Outcome: "abandoned"},
		},
	}
	for i := range f.Cycles {
		c := &f.Cycles[i]
		c.NodeID, c.PodUID, c.NativeUID, c.Generation = c.Step, "pod-"+c.Step, "native", c.Sequence
	}
	released := f.Cycles[4]
	f.Audits = []AssistStatsAudit{{HoldAudit: HoldAudit{
		Kind: "cycle", Step: released.Step, NodeID: released.NodeID, PodUID: released.PodUID,
		Cycle: &AssistCycleChange{Operation: "abandon_ack", NativeUID: released.NativeUID, Generation: released.Generation},
	}}}
	c, repos := aggregateStats(t, []AssistStatsRun{f})
	if c.FailedSteps != 2 || c.AssistedFailedRuns != 1 || c.FailedStepsWithoutRecordedHold != 0 || c.ReleasedHolds != 1 {
		t.Fatalf("recovered step leaked into current failures or hold history was lost: %+v", c)
	}
	if len(repos) != 1 || !reflect.DeepEqual(repos[0].AssistStatsCounts, c) {
		t.Fatalf("repository failure totals differ: %+v", repos)
	}
	f.Run.Steps = f.Run.Steps[:1]
	f.Cycles, f.Audits = f.Cycles[:2], nil
	c, _ = aggregateStats(t, []AssistStatsRun{f})
	if c.FailedSteps != 0 || c.AssistedFailedRuns != 0 {
		t.Fatalf("run with only a green resumed step still has failures: %+v", c)
	}
}

func TestAuthorCommitFailureCountedAsNotOffered(t *testing.T) {
	r := Run{RunSummary: stepmodel.RunSummary{ID: "author-commit", Repo: "origin/team/repo", Status: stepmodel.RunFailed, Steps: []stepmodel.RunStep{{Path: "test", Status: stepmodel.StepFailed}}}, Origin: model.RunOrigin{RunCause: model.RunCause{AssistRequested: true}}}
	r.Admission.Plan.Entries = []admissioncontract.PlanEntry{{Path: "test", HoldRefusal: admissioncontract.HoldAuthorCommit}}
	c, _ := aggregateStats(t, []AssistStatsRun{{Run: r}})
	if c.HoldsNotOffered != 1 || len(c.NotOfferedReasons) != 1 || c.NotOfferedReasons[0].Reason != "not armed: author: needs a commit" {
		t.Fatalf("author refusal lost: %+v", c)
	}
}
