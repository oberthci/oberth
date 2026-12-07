package main

import (
	"strings"
	"testing"
	"time"

	wfv1 "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

func TestReleaseBuildReuseRequiresExactCommit(t *testing.T) {
	t.Parallel()
	commit := strings.Repeat("a", 40)
	repo := "origin/team/widget"
	history := statefake.NewRuns(func() time.Time { return time.Time{} })
	history.SeedRun(stateport.Run{RunSummary: stepmodel.RunSummary{ID: "build", Repo: repo, Ref: "refs/heads/main", CommitSHA: &commit, Status: stepmodel.RunPassed}, Origin: model.RunOrigin{RunCause: model.RunCause{Trigger: model.TriggerBranch}}, HasAdmission: true, Admission: admissioncontract.PreparedView{SelectedFile: workflowpolicy.BuildFile}})
	request := app.Request{Repository: repo, Release: true, Trigger: model.TriggerTag, Ref: sourcecontract.Ref{Name: "refs/tags/v1.2.3", ObjectSHA: commit, CommitSHA: commit}, ReleaseHead: sourcecontract.Ref{Name: "refs/heads/main", ObjectSHA: commit, CommitSHA: commit}}
	facts, err := app.VerifiedReleaseFacts(t.Context(), request, workflowpolicy.ReleaseFile, history)
	if err != nil || facts.BuildStatus != string(stepmodel.RunPassed) {
		t.Fatal(facts, err)
	}
	request.Ref.CommitSHA = strings.Repeat("b", 40)
	request.Ref.ObjectSHA = request.Ref.CommitSHA
	facts, err = app.VerifiedReleaseFacts(t.Context(), request, workflowpolicy.ReleaseFile, history)
	if err == nil || facts.BuildStatus != "" {
		t.Fatal("new commit reused release build evidence", facts, err)
	}
}

func TestReleaseCancelledBuildReuseRequiresExactInputs(t *testing.T) {
	t.Parallel()
	for _, trigger := range []model.RunTrigger{model.TriggerBranch, model.TriggerPromotion, model.TriggerSchedule, model.TriggerTag} {
		for _, change := range []string{"neutral", "older-commit", "other-repository", "unrelated-cancellation", "pipeline", "defaults", "template", "intervening-pipeline", "failed-step", "failed-attempt", "missing-steps"} {
			t.Run(string(trigger)+"/"+change, func(t *testing.T) {
				checkReleaseCancellationReuse(t, trigger, change)
			})
		}
	}
}

func checkReleaseCancellationReuse(t *testing.T, trigger model.RunTrigger, change string) {
	t.Helper()
	commit, repo := strings.Repeat("a", 40), "origin/team/widget"
	history := statefake.NewRuns(func() time.Time { return time.Time{} })
	old := stateport.Run{RunSummary: stepmodel.RunSummary{ID: "build", Repo: repo, Ref: "refs/heads/main", ObjectSHA: commit, CommitSHA: &commit, Status: stepmodel.RunPassed}, Sequence: 1,
		Origin: model.RunOrigin{RunCause: model.RunCause{Trigger: trigger}}, HasAdmission: true,
		Admission: admissioncontract.PreparedView{Repository: repo, RunID: "build", CommitSHA: commit, ObjectSHA: commit, Trigger: trigger,
			SelectedFile: workflowpolicy.BuildFile, FileBlob: strings.Repeat("b", 40), Workflow: &wfv1.Workflow{},
			Plan:      admissioncontract.Plan{Exact: true, Entries: []admissioncontract.PlanEntry{{Path: "build"}}},
			Templates: []admissioncontract.TemplateSnapshot{{Namespace: "ci", Name: "shared", UID: "uid", ResourceVersion: "1", Spec: []byte(`{"templates":[]}`)}}}}
	old.Admission.Defaults.Digest = "defaults-v1"
	cancelled := old.Clone()
	cancelled.ID, cancelled.Admission.RunID, cancelled.Sequence, cancelled.Status = "cancelled", "cancelled", 2, stepmodel.RunCancelled
	steps := changeReleaseReuse(&old, &cancelled, change)
	history.SeedRun(old)
	history.SeedRun(cancelled)
	history.SeedSteps(cancelled.ID, steps)
	if change == "intervening-pipeline" {
		newest := cancelled.Clone()
		newest.ID, newest.Admission.RunID, newest.Sequence, newest.Admission.FileBlob = "newest", "newest", 3, old.Admission.FileBlob
		history.SeedRun(newest)
		history.SeedSteps(newest.ID, steps)
	}
	request := app.Request{Repository: repo, Release: true, Trigger: model.TriggerTag,
		Ref:         sourcecontract.Ref{Name: "refs/tags/v1.2.3", ObjectSHA: commit, CommitSHA: commit},
		ReleaseHead: sourcecontract.Ref{Name: "refs/heads/main", ObjectSHA: commit, CommitSHA: commit}}
	facts, err := app.VerifiedReleaseFacts(t.Context(), request, workflowpolicy.ReleaseFile, history)
	wantPass := change == "neutral" || change == "unrelated-cancellation"
	if wantPass != (err == nil) {
		t.Fatal("release build reused incompatible or unrelated evidence", facts, err)
	}
	wantStatus := ""
	if wantPass {
		wantStatus = string(stepmodel.RunPassed)
	}
	if facts.BuildStatus != wantStatus {
		t.Fatal("release refusal supplied passing evidence", facts, err)
	}
	if trigger != model.TriggerBranch {
		rows, err := service.LatestBuild(t.Context(), history, repo, commit)
		if err != nil || len(rows) != 0 {
			t.Fatal("release trigger scope leaked into promotion history", len(rows), err)
		}
	}
}

func changeReleaseReuse(old, cancelled *stateport.Run, change string) []stepmodel.RunStep {
	steps := []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepSkipped}}
	switch change {
	case "older-commit":
		old.CommitSHA, old.ObjectSHA = new(strings.Repeat("c", 40)), strings.Repeat("c", 40)
		old.Admission.CommitSHA, old.Admission.ObjectSHA = *old.CommitSHA, old.ObjectSHA
	case "other-repository":
		old.Repo, old.Admission.Repository = "origin/team/other", "origin/team/other"
	case "unrelated-cancellation":
		cancelled.CommitSHA, cancelled.ObjectSHA = new(strings.Repeat("c", 40)), strings.Repeat("c", 40)
		cancelled.Admission.CommitSHA, cancelled.Admission.ObjectSHA = *cancelled.CommitSHA, cancelled.ObjectSHA
		steps[0].Status = stepmodel.StepFailed
	case "pipeline", "intervening-pipeline":
		cancelled.Admission.FileBlob = strings.Repeat("d", 40)
	case "defaults":
		cancelled.Admission.Defaults.Digest = "defaults-v2"
	case "template":
		cancelled.Admission.Templates[0].ResourceVersion = "2"
	case "failed-step":
		steps[0].Status = stepmodel.StepFailed
	case "failed-attempt":
		steps[0].Status, steps[0].AttemptCount = stepmodel.StepPassed, 1
		steps[0].Attempts = []stepmodel.StepAttempt{{NodeID: "failed", Status: stepmodel.StepFailed}}
	case "missing-steps":
		steps = nil
	}
	return steps
}
