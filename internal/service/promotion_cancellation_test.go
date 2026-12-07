package service_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	wfv1 "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPromoteCancelledBuildRetainsBlockingFailure(t *testing.T) {
	t.Parallel()
	for _, allow := range []bool{false, true} {
		for _, evidence := range []string{"exit-7", "retained-class", "failed-attempt", "run-failure", "missing-admission", "missing-selector", "missing-workflow", "missing-steps", "unknown-step", "unfinished-step", "inexact-steps", "cancelled-failed-step"} {
			t.Run(fmt.Sprintf("%t/%s", allow, evidence), func(t *testing.T) {
				f := setup(t)
				passed := promotionAdmission(f.seed(stepmodel.RunPassed))
				f.store.native.SeedRun(passed)
				cancelled := passed.Clone()
				cancelled.ID, cancelled.Sequence, cancelled.Status = strings.Repeat("d", 32), 0, stepmodel.RunCancelled
				cancelled, steps := cancelledBuildEvidence(cancelled, evidence)
				f.store.native.SeedRun(cancelled)
				f.store.native.SeedSteps(cancelled.ID, steps)
				promotionPolicy(f, allow)
				reason := map[string]string{
					"exit-7":                "Cancelled build has failed steps.",
					"retained-class":        "Cancelled build has failed steps.",
					"failed-attempt":        "Cancelled build has failed steps.",
					"cancelled-failed-step": "Cancelled build has failed steps.",
					"run-failure":           "Cancelled build retains a failure.",
				}[evidence]
				if reason == "" {
					reason = "Cancelled build evidence incomplete."
				}
				assertCancelledPromotionRefusal(t, f, cancelled.ID, reason)
			})
		}
	}
}

func TestPromoteCancelledBuildWorkflowBoundary(t *testing.T) {
	t.Parallel()
	for _, allow := range []bool{false, true} {
		for _, change := range []string{"shared-template", "template-content", "template-version", "defaults", "file-blob", "missing-old-workflow", "intervening-version", "same-inputs", "fresh-pass"} {
			t.Run(fmt.Sprintf("%t/%s", allow, change), func(t *testing.T) {
				testPromotionWorkflowBoundary(t, allow, change)
			})
		}
	}
}

func testPromotionWorkflowBoundary(t *testing.T, allow bool, change string) {
	t.Helper()
	f := setup(t)
	passed := promotionAdmission(f.seed(stepmodel.RunPassed))
	if change == "missing-old-workflow" {
		passed.Admission.Workflow = nil
	}
	f.store.native.SeedRun(passed)
	cancelled := promotionAdmission(passed.Clone())
	cancelled.ID, cancelled.Sequence, cancelled.Status = strings.Repeat("d", 32), 0, stepmodel.RunCancelled
	cancelled.Ref = "refs/heads/accidental"
	cancelled.Admission.RunID, cancelled.Admission.Ref, cancelled.Admission.Digest = cancelled.ID, cancelled.Ref, "different-per-run-digest"
	changePromotionInputs(&cancelled, change)
	wantID := passed.ID
	if change == "fresh-pass" {
		fresh := cancelled.Clone()
		fresh.ID, fresh.Status = strings.Repeat("e", 32), stepmodel.RunPassed
		f.store.native.SeedRun(fresh)
		wantID = fresh.ID
	}
	f.store.native.SeedRun(cancelled)
	f.store.native.SeedSteps(cancelled.ID, neutralPromotionSteps())
	if change == "intervening-version" {
		newest := passed.Clone()
		newest.ID, newest.Sequence, newest.Status = strings.Repeat("f", 32), 0, stepmodel.RunCancelled
		f.store.native.SeedRun(newest)
		f.store.native.SeedSteps(newest.ID, neutralPromotionSteps())
		cancelled = newest
	}
	promotionPolicy(f, allow)
	if change == "same-inputs" || change == "fresh-pass" {
		out := promote(t, f)
		if out.TestedRunID != wantID {
			t.Fatal("compatible admission lost passing evidence", out)
		}
		checkFastForwardRecord(t, f, out)
		return
	}
	assertCancelledPromotionRefusal(t, f, cancelled.ID, "Build workflow inputs changed.")
}

func promotionAdmission(r stateport.Run) stateport.Run {
	r.Admission.Workflow = &wfv1.Workflow{}
	r.Admission.FileBlob = strings.Repeat("c", 40)
	r.Admission.Defaults.WorkflowDefaults = []byte(`{"spec":{"serviceAccountName":"ci"}}`)
	r.Admission.Defaults.Digest = "defaults-v1"
	r.Admission.Templates = []admissioncontract.TemplateSnapshot{{Namespace: "ci", Name: "shared", UID: "shared-uid", ResourceVersion: "1", Spec: []byte(`{"templates":[{"name":"test","container":{"image":"tests:v1"}}]}`)}}
	return r
}

func neutralPromotionSteps() []stepmodel.RunStep {
	return []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepSkipped}, {Path: "test", Status: stepmodel.StepSkipped}}
}

func promotionPolicy(f *fixture, allow bool) {
	f.source.File = func(context.Context, string, string) (gitport.Ref, gitport.File, error) {
		base := strings.Repeat("b", 40)
		body := fmt.Sprintf("uplinks_may_promote: true\nallow_without_branch_ci: %t\n", allow)
		return gitport.Ref{Name: "refs/heads/main", ObjectSHA: base, CommitSHA: base}, gitport.File{Bytes: []byte(body)}, nil
	}
}

func assertCancelledPromotionRefusal(t *testing.T, f *fixture, id, reason string) {
	t.Helper()
	call, err := f.s.PreparePromote(t.Context(), workerCaller(), apicontract.PromoteArgs{Repo: repository, SHA: head})
	var refusal *publicerr.Error
	if call != nil || !errors.As(err, &refusal) || refusal.Code() != publicerr.Forbidden || refusal.Reason() != reason || publicerr.CheckMessage(refusal.Reason(), 40) != nil {
		t.Fatal("cancelled build allowed unsafe fallback", err)
	}
	if !strings.Contains(refusal.Detail, "Run: "+id) || !strings.Contains(refusal.Detail, "Status: cancelled") || !strings.Contains(refusal.Detail, "Next:") {
		t.Fatal("refusal lost judged run, status or remedy", refusal)
	}
	if len(f.store.native.PublicationValues()) != 0 {
		t.Fatal("unsafe evidence published")
	}
}

func cancelledBuildEvidence(cancelled stateport.Run, evidence string) (stateport.Run, []stepmodel.RunStep) {
	steps := neutralPromotionSteps()
	switch evidence {
	case "exit-7":
		steps[0].Status, steps[0].FailureClass, steps[0].DisplayReason = stepmodel.StepFailed, stepmodel.FailureAuthor, "exited with code 7"
		steps[1].Status, steps[1].FailureClass, steps[1].DisplayReason = stepmodel.StepFailed, stepmodel.FailureCancelled, "stopped"
	case "retained-class":
		steps[0].FailureClass = stepmodel.FailureAuthor
	case "failed-attempt":
		steps[0].Status, steps[0].AttemptCount = stepmodel.StepPassed, 1
		steps[0].Attempts = []stepmodel.StepAttempt{{NodeID: "failed", Status: stepmodel.StepFailed}}
	case "run-failure":
		cancelled.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor, Step: "build"}
	case "missing-admission":
		cancelled.HasAdmission = false
	case "missing-selector":
		cancelled.Admission.SelectedFile = ""
	case "missing-workflow":
		cancelled.Admission.Workflow = nil
	case "missing-steps":
		steps = nil
	case "inexact-steps":
		cancelled.Admission.Plan.Exact = false
	case "cancelled-failed-step":
		steps[0].Status, steps[0].FailureClass = stepmodel.StepFailed, stepmodel.FailureCancelled
	}
	if status := map[string]stepmodel.StepStatus{"unknown-step": stepmodel.StepUnknown, "unfinished-step": stepmodel.StepRunning}[evidence]; status != "" {
		steps[0].Status = status
	}
	return cancelled, steps
}

func changePromotionInputs(cancelled *stateport.Run, change string) {
	switch change {
	case "shared-template", "fresh-pass", "intervening-version":
		cancelled.Admission.Templates[0].ResourceVersion = "2"
		cancelled.Admission.Templates[0].Spec = []byte(`{"templates":[{"name":"test","container":{"image":"tests:v2"}}]}`)
	case "template-content":
		cancelled.Admission.Templates[0].Spec = []byte(`{"templates":[{"name":"test","container":{"image":"tests:v2"}}]}`)
	case "template-version":
		cancelled.Admission.Templates[0].ResourceVersion = "2"
	case "defaults":
		cancelled.Admission.Defaults.WorkflowDefaults = []byte(`{"spec":{"serviceAccountName":"new-ci"}}`)
		cancelled.Admission.Defaults.Digest = "defaults-v2"
	case "file-blob":
		cancelled.Admission.FileBlob = strings.Repeat("b", 40)
	case "same-inputs":
		cancelled.Admission.Templates[0].Spec = []byte(`{ "templates": [ { "container": { "image": "tests:v1" }, "name": "test" } ] }`)
	}
}
