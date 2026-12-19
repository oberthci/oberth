package service_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type scopedFactLineCase struct {
	name  string
	facts []stepmodel.FailureFact
	want  string
	count int
}

func TestFailureEvidenceScopedFactLines(t *testing.T) {
	walk := []stepmodel.FailureFact{{Kind: "Pod", Reason: "Error", ExitCode: new(int32(1))}}
	for _, kind := range []string{"Workflow", "Pod"} {
		for i := range 4 {
			walk = append(walk, stepmodel.FailureFact{Kind: kind, Reason: "PRIVATE_SENTINEL", UID: strings.Repeat("x", i+1), Count: 1})
		}
	}
	for _, tc := range []scopedFactLineCase{
		{"walk-eight-withheld-facts", walk, "Pod exit 1", 1},
		{"remaining-useful-content", []stepmodel.FailureFact{
			{Kind: "Workflow", Reason: "FailedCreate"},
			{Kind: "Pod", Reason: "Error"},
			{Kind: "Pod", Reason: "PRIVATE_SENTINEL", ExitCode: new(int32(2))},
			{Kind: "Pod", Reason: "OOMKilled", ExitCode: new(int32(137))},
			{Kind: "Node", Reason: "Error", ExitCode: new(int32(1))},
		}, "Workflow FailedCreate\nPod Error\nPod exit 2\nPod OOMKilled exit 137", 4},
	} {
		for _, reader := range []actor.Actor{caller(), admin()} {
			t.Run(tc.name+"/"+reader.Identity, func(t *testing.T) {
				tc.check(t, reader)
			})
		}
	}
}

func (tc scopedFactLineCase) check(t *testing.T, reader actor.Actor) {
	t.Helper()
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	r.Origin.WorkflowUID = "own-workflow"
	d := &stepmodel.NativeDiagnostic{Source: "pod", WorkflowUID: "own-workflow", Evidence: "RAW_SENTINEL", FailureFacts: tc.facts}
	originalReason := d.FailureFacts[0].Reason
	r.Detail, r.Diagnostic = "opaque", d
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepFailed, Detail: "opaque", Diagnostic: d}})
	want := "Failure evidence:\ndetail withheld: admin only\nask the operator for the raw evidence\n" + tc.want
	if reader.Admin {
		want = "Failure evidence:\nRAW_SENTINEL"
	}
	for _, summary := range failureReadViews(t, f, reader) {
		if summary.Detail != want {
			t.Errorf("wrong run evidence lines: %q, want %q", summary.Detail, want)
		}
		for _, step := range summary.Steps {
			if step.Detail != want {
				t.Errorf("wrong step evidence lines: %q, want %q", step.Detail, want)
			}
		}
		if !reader.Admin && (summary.Diagnostic == nil || len(summary.Diagnostic.FailureFacts) != tc.count) {
			t.Fatal("wrong scoped facts", summary.Diagnostic)
		}
	}
	if d.FailureFacts[0].Reason != originalReason || d.Evidence != "RAW_SENTINEL" {
		t.Fatal("stored evidence mutated")
	}
}

func TestHoldEndingFactVisibility(t *testing.T) {
	for _, reader := range []actor.Actor{caller(), admin()} {
		for _, reason := range []string{"workflow deadline", "notice window", "assist window", "native deadline", "4h hold cap", "cancelled", "hold expired", "hold released", "interrupted", "PRIVATE_SENTINEL"} {
			t.Run(reader.Identity+"/"+reason, func(t *testing.T) {
				checkHoldEndingFactVisibility(t, reader, reason)
			})
		}
	}
}

func checkHoldEndingFactVisibility(t *testing.T, reader actor.Actor, reason string) {
	t.Helper()
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	r.Origin.WorkflowUID = "own-workflow"
	r.Diagnostic = &stepmodel.NativeDiagnostic{Source: "pod", WorkflowUID: "own-workflow", FailureFacts: []stepmodel.FailureFact{{Kind: "Hold", Reason: reason, ExitCode: new(int32(2))}}}
	f.store.native.SeedRun(r)
	want := reason
	if reason == "hold expired" || reason == "hold released" {
		want = strings.TrimPrefix(reason, "hold ")
	}
	if stepmodel.HoldExpiryReason(reason) {
		want = "expired (" + reason + ")"
	}
	for _, summary := range failureReadViews(t, f, reader) {
		if reason == "PRIVATE_SENTINEL" || reason == "workflow deadline" {
			if strings.Contains(summary.Detail, reason) {
				t.Fatal("unknown hold reason disclosed", summary.Detail)
			}
		} else if !strings.Contains(summary.Detail, "hold ended: "+want) {
			t.Fatal("hold ending hidden", summary.Detail)
		} else if !strings.Contains(summary.Detail, "command exited with code 2") {
			t.Fatal("original command exit hidden", summary.Detail)
		}
	}
}
