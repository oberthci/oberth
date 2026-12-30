package service_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestReportOnlyOnFullRunGet(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepPassed, Report: &stepmodel.StepReport{Parameter: "journey", Value: "whole report"}}})
	for _, view := range []string{"summary", "full", "steps"} {
		call, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: r.ID, View: view})
		got, err := execute(t.Context(), call, err)
		if err != nil || len(got.Steps) != 1 {
			t.Fatal(err, got.Steps)
		}
		report := got.Steps[0].Report
		if view == "full" {
			if report == nil || report.Parameter != "journey" || report.Value != "whole report" {
				t.Fatal(report)
			}
		} else if report != nil {
			t.Fatal("compact view retained report", view)
		}
	}
}

func TestRunGetSummaryKeepsNonPassingAndRetriedStepReferences(t *testing.T) {
	t.Parallel()
	f := setup(t)
	r := f.seed(stepmodel.RunRunning)
	r.Origin.WorkflowUID = "own"
	f.store.native.SeedRun(r)
	steps := []stepmodel.RunStep{
		{Path: "first-pass", Status: stepmodel.StepPassed, AttemptCount: 1},
		{Path: "retry", Status: stepmodel.StepPassed, AttemptCount: 2},
		{Path: "retry-from-history", Status: stepmodel.StepPassed},
		{Path: "failed", Status: stepmodel.StepFailed, DisplayReason: "exited with code 7", FailureClass: stepmodel.FailureAuthor},
		{Path: "running", Status: stepmodel.StepRunning},
		{Path: "skipped", Status: stepmodel.StepSkipped, DisplayReason: "not reached"},
	}
	for i := range steps {
		step := &steps[i]
		step.Name = step.Path
		step.Diagnostic = &stepmodel.NativeDiagnostic{Source: "pod", WorkflowUID: "own"}
		step.Attempts = []stepmodel.StepAttempt{{NodeID: step.Path, Status: step.Status}}
		step.Logs = []stepmodel.LogSelector{{NodeID: step.Path, Container: "main"}, {NodeID: step.Path, Container: "wait"}}
	}
	steps[2].Attempts = append(steps[2].Attempts, stepmodel.StepAttempt{NodeID: "retry-after-failure", Status: stepmodel.StepPassed})
	f.store.native.SeedSteps(r.ID, steps)
	reader := &timingReadFixture{value: stepmodel.NativeTiming{WorkflowUID: "own", Incomplete: true}}
	f.c.Timing = reader
	f.restart(t)
	call, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: r.ID, StepLimit: 5})
	got, err := execute(t.Context(), call, err)
	if err != nil || len(got.Steps) != 5 || got.NextStepOffset == nil || *got.NextStepOffset != 5 {
		t.Fatalf("default page: %+v, %v", got, err)
	}
	if got.Timing == nil || reader.calls != 1 || len(reader.paths) != 0 {
		t.Errorf("default timing: workflow=%v reads=%d step paths=%v", got.Timing, reader.calls, reader.paths)
	}
	checkSummaryStepReferences(t, got.Steps)
	if failed := got.Steps[3]; failed.FailureClass != stepmodel.FailureAuthor || failed.DisplayReason != "exited with code 7" {
		t.Errorf("failed step lost its cause: %+v", failed)
	}
	checkSummarySkippedContinuation(t, f, r.ID, *got.NextStepOffset)
}

func checkSummaryStepReferences(t *testing.T, steps []stepmodel.RunStep) {
	t.Helper()
	first := steps[0]
	if first.Logs != nil || first.Attempts != nil || first.AttemptCount != 1 {
		t.Errorf("first pass retained extra fields or lost count: %+v", first)
	}
	for _, step := range steps[1:] {
		if len(step.Logs) != 1 || step.Logs[0].Container != "main" || len(step.Attempts) == 0 || step.Attempts[0].NodeID != step.Path {
			t.Errorf("summary lost actionable references: %+v", step)
		}
		if step.Timing != nil || strings.Contains(step.Detail, "Native timing") {
			t.Errorf("summary included per-step timing: %+v", step)
		}
	}
}

func checkSummarySkippedContinuation(t *testing.T, f *fixture, id string, offset int) {
	t.Helper()
	call, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: id, StepOffset: offset})
	got, err := execute(t.Context(), call, err)
	if err != nil || len(got.Steps) != 1 || got.NextStepOffset != nil {
		t.Fatalf("default continuation: %+v, %v", got, err)
	}
	if skipped := got.Steps[0]; skipped.Status != stepmodel.StepSkipped || skipped.DisplayReason != "not reached" || len(skipped.Logs) != 1 || len(skipped.Attempts) != 1 {
		t.Errorf("skipped step lost its reason or references: %+v", skipped)
	}
}
