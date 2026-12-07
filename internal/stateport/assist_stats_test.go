package stateport

import (
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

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
