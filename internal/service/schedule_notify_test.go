package service_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func nightlyFixture(t *testing.T, f *fixture) func(int, string, string, stepmodel.RunStatus) stateport.Run {
	t.Helper()
	return func(n int, entry, marker string, status stepmodel.RunStatus) stateport.Run {
		t.Helper()
		id := fmt.Sprintf("%032x", n)
		r := ciRun(id, "refs/heads/main", head, model.TriggerSchedule)
		r.Origin.WorkflowName, r.Origin.ScheduleEntry = id, entry
		r.Origin.RequestedFile, r.Admission.SelectedFile = ".oberth/night.yaml", ".oberth/night.yaml"
		r.Admission.ScheduleEntry = entry
		if entry != "off" {
			r.Admission.Plan.Notify = model.ScheduleNotify{IssueOnFailure: true, Step: "build", Parameter: "night"}
		}
		if entry == "manual" {
			r.Origin.WorkflowName = "manual-workflow"
		}
		if entry == "rerun" {
			r.Origin.RerunOf = "previous"
		}
		f.store.native.SeedRun(r)
		step := stepmodel.RunStep{Name: "build", Path: "build", Status: stepmodel.StepPassed}
		// A progress write may fail before the terminal callback. Its stale
		// marker must never count as recovery.
		step.ScheduleOutcome = "ran"
		f.store.native.SeedSteps(id, []stepmodel.RunStep{step})
		step.ScheduleOutcome = marker
		o := service.FinishedRun{RunID: id, Status: status, Steps: []stepmodel.RunStep{step}}
		if status == stepmodel.RunFailed {
			o.Failure = authorFailure()
		}
		if err := f.s.Finished(t.Context(), o); err != nil {
			t.Fatal(err)
		}
		got, err := f.store.native.Run(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
}

func checkScheduledFailure(t *testing.T, f *fixture, red stateport.Run) {
	t.Helper()
	issues := ciIssues(t, f)
	if len(issues) != 1 || issues[0].CIWorkID != red.ID || !strings.Contains(issues[0].Title, "demo") {
		t.Fatal("missing scheduled issue", issues)
	}
}

func checkSkipEvent(t *testing.T, f *fixture, skipped stateport.Run) {
	t.Helper()
	if skipped.DisplayReason != "Skipped by workflow" || skipped.Status != stepmodel.RunPassed || !skipped.ScheduleSkipped {
		t.Fatal("passed without skip qualification", skipped.DisplayReason)
	}
	events, err := f.store.native.Events(t.Context(), stateport.EventFilter{RunIDs: []string{skipped.ID}, Kinds: []model.EventKind{model.EventRunFinished}, Limit: 5})
	if err != nil || len(events.Events) != 1 || !strings.Contains(string(events.Events[0].Data), `"schedule_skipped":true`) {
		t.Fatal("wrong skip event", events, err)
	}
}

func TestNightlyIgnoresManualAndDisabled(t *testing.T) {
	f := setup(t)
	finish := nightlyFixture(t, f)

	for n, entry := range []string{"off", "manual", "rerun"} {
		finish(n+1, entry, "", stepmodel.RunFailed)
	}
	if len(ciIssues(t, f)) != 0 {
		t.Fatal("unrelated alert")
	}
}

func TestNightlyOutcome(t *testing.T) {
	f := setup(t)
	finish := nightlyFixture(t, f)
	red := finish(4, "demo", "skipped", stepmodel.RunFailed)
	checkScheduledFailure(t, f, red)
	skipped := finish(5, "demo", "skipped", stepmodel.RunPassed)
	checkSkipEvent(t, f, skipped)
	finish(6, "demo", "", stepmodel.RunCancelled)
	finish(7, "second", "ran", stepmodel.RunPassed)
	main := seedCI(f, fmt.Sprintf("%032x", 8), "refs/heads/main", model.TriggerBranch)
	finishCI(t, f, main.ID, stepmodel.RunPassed)
	if issue := ciIssues(t, f)[0]; issue.State != model.IssueOpen || issue.Occurrences != 1 || issue.CIWorkID != red.ID {
		t.Fatal("false recovery", issue)
	}
	for i, v := range []string{"", "invalid"} {
		if r := finish(9+i, "demo", v, stepmodel.RunPassed); r.Status != stepmodel.RunFailed {
			t.Fatal("invalid marker passed", v)
		}
	}
	green := finish(11, "demo", "ran", stepmodel.RunPassed)
	if issue := ciIssues(t, f)[0]; issue.State != model.IssueClosed || issue.Occurrences != 3 || issue.CIWorkID != green.ID {
		t.Fatal("missing recovery", issue)
	}
}
