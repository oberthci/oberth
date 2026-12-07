package app_test

import (
	"context"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

type releaseCancellationHistory struct {
	releaseHistory
	steps []stepmodel.RunStep
}

func (h releaseCancellationHistory) Steps(ctx context.Context, _ string) ([]stepmodel.RunStep, error) {
	return h.steps, ctx.Err()
}

func TestReleaseBuildUsesPromotionCancellationSelection(t *testing.T) {
	for _, change := range []string{"neutral", "failed step", "failed attempt", "retained failure class", "unfinished attempt", "run failure", "missing steps", "inexact", "unknown selector", "changed inputs", "older failure", "older assisted", "older running"} {
		t.Run(change, func(t *testing.T) {
			r := releaseRequest()
			passed := buildHistory()[0]
			passed.Admission.Workflow = &wf.Workflow{}
			passed.Admission.FileBlob = "pipeline-v1"
			passed.Admission.Plan = admissioncontract.Plan{Exact: true, Entries: []admissioncontract.PlanEntry{{Path: "build"}}}
			passed.Exact = true
			passed.LogicalStepCounts = stepmodel.LogicalStepCounts{Total: 1, Exact: true, Skipped: 1}
			cancelled := passed.Clone()
			cancelled.ID, cancelled.Sequence, cancelled.Status = "cancelled", 2, stepmodel.RunCancelled
			cancelled.Origin.Trigger = model.TriggerPromotion
			h := releaseCancellationHistory{releaseHistory: releaseHistory{cancelled, passed}, steps: []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepSkipped}}}
			changeReleaseCancellation(change, &h)
			rows, selectionErr := service.LatestReleaseBuild(t.Context(), h, r.Repository, r.Ref.CommitSHA)
			facts, err := app.VerifiedReleaseFacts(t.Context(), r, workflowpolicy.ReleaseFile, h)
			if change == "neutral" {
				if selectionErr != nil || len(rows) != 1 || rows[0].ID != passed.ID || err != nil || facts.BuildStatus != "passed" {
					t.Fatal("neutral cancellation blocked tagging promoted commit", rows, selectionErr, facts, err)
				}
				return
			}
			expectRefusal(t, err, "release_build")
			if facts.BuildStatus != "" {
				t.Fatal("unsafe build supplied release facts", facts)
			}
		})
	}
}

func changeReleaseCancellation(change string, h *releaseCancellationHistory) {
	switch change {
	case "failed step":
		h.steps[0].Status = stepmodel.StepFailed
	case "failed attempt":
		h.steps[0].AttemptCount = 1
		h.steps[0].Attempts = []stepmodel.StepAttempt{{NodeID: "failed", Status: stepmodel.StepFailed}}
	case "retained failure class", "unfinished attempt":
		changeReleaseAttempt(change, h)
	case "run failure":
		h.releaseHistory[0].Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
	case "missing steps":
		h.steps = nil
	case "inexact":
		h.releaseHistory[0].Exact = false
	case "unknown selector":
		h.releaseHistory[0].Admission.SelectedFile = ""
	case "changed inputs":
		h.releaseHistory[0].Admission.FileBlob = "pipeline-v2"
	case "older failure":
		h.releaseHistory[1].Status = stepmodel.RunFailed
	case "older assisted":
		h.releaseHistory[1].Origin.Assisted = true
	case "older running":
		h.releaseHistory[1].Status = stepmodel.RunRunning
	}
}

func changeReleaseAttempt(change string, h *releaseCancellationHistory) {
	if change == "retained failure class" {
		h.steps[0].FailureClass = stepmodel.FailureAuthor
		return
	}
	h.steps[0].AttemptCount = 1
	h.steps[0].Attempts = []stepmodel.StepAttempt{{NodeID: "unfinished", Status: stepmodel.StepRunning}}
}
