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
	c, repos := AggregateAssistStats(facts)
	want := []model.AssistReasonCount{{Reason: "not armed: reads a secret", Count: 1}, {Reason: "not armed: shared storage", Count: 2}}
	if !reflect.DeepEqual(c.NotOfferedReasons, want) || c.HoldsNotOffered != 3 || c.AssistedFailedRuns != 1 {
		t.Fatal("not-offered buckets changed counts or split shared storage", c)
	}
	want = append([]model.AssistReasonCount{{Reason: "native deadline too soon", Count: 1}}, want...)
	want = append(want, model.AssistReasonCount{Reason: "shared storage", Count: 2})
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
	if c.Resumes != 1 || c.HoldToResumeUnknown != 1 || c.TimeSavedUnknown != 1 || c.TimeSavedResumes != 0 {
		t.Fatal("missing cycle lost unknown duration samples", c)
	}
	if c.HoldToResumeSeconds != nil || c.TimeSavedSeconds != nil || c.MedianTimeSavedSeconds != nil {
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
