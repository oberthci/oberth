package service_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNativePlaceholderOmittedWithoutLosingEvidence(t *testing.T) {
	for _, reader := range []actor.Actor{caller(), admin()} {
		for _, evidence := range []string{"", "RAW_SENTINEL"} {
			t.Run(reader.Identity+evidence, func(t *testing.T) {
				checkNativePlaceholderCase(t, reader, evidence)
			})
		}
	}
}

func checkNativePlaceholderCase(t *testing.T, reader actor.Actor, evidence string) {
	t.Helper()
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	r.Origin.WorkflowUID = "own-workflow"
	d := &stepmodel.NativeDiagnostic{Source: "pod", WorkflowUID: "own-workflow", Evidence: evidence}
	r.Detail, r.Diagnostic = "opaque", d
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{
		{Path: "first", Name: "first", Status: stepmodel.StepFailed, Detail: "opaque", Diagnostic: d},
		{Path: "second", Name: "second", Status: stepmodel.StepFailed, Diagnostic: d},
		{Path: "third", Name: "third", Status: stepmodel.StepFailed, Detail: "opaque"},
	})
	want := ""
	if evidence != "" {
		want = "Failure evidence:\ndetail withheld: admin only\nask the operator for the raw evidence"
		if reader.Admin {
			want = "Failure evidence:\nRAW_SENTINEL"
		}
	}
	for _, view := range failureReadViews(t, f, reader) {
		checkNativePlaceholderView(t, view, want)
	}
}

func checkNativePlaceholderView(t *testing.T, view stepmodel.RunSummary, want string) {
	t.Helper()
	if view.Detail != want {
		t.Errorf("summary detail %q, want %q", view.Detail, want)
	}
	for _, step := range view.Steps {
		expected := want
		if step.Path == "third" {
			expected = ""
		}
		if step.Detail != expected {
			t.Errorf("step %s detail %q, want %q", step.Path, step.Detail, expected)
		}
	}
	if strings.Contains(view.Detail, "opaque") {
		t.Fatal("raw detail escaped")
	}
}
