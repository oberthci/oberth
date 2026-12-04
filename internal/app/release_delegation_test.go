package app_test

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

func TestDelegationReviewReleaseFactsRefuseSupersededRun(t *testing.T) {
	r := releaseRequest()
	facts, err := app.VerifiedReleaseFacts(t.Context(), r, workflowpolicy.ReleaseFile, buildHistory())
	if err != nil {
		t.Fatal(err)
	}
	old := stateport.Run{RunSummary: stepmodel.RunSummary{ID: "failed-original", Repo: r.Repository, Ref: r.Ref.Name, Status: stepmodel.RunFailed}, Origin: model.RunOrigin{RunCause: model.RunCause{Trigger: model.TriggerTag}}, Sequence: 1, Release: true, HasAdmission: true, Admission: admissioncontract.PreparedView{Workflow: &wf.Workflow{}, Repository: r.Repository, Ref: r.Ref.Name, ObjectSHA: r.Ref.ObjectSHA, CommitSHA: r.Ref.CommitSHA, Trigger: r.Trigger, SelectedFile: workflowpolicy.ReleaseFile}}
	for name, value := range facts.Parameters() {
		old.Admission.Workflow.Spec.Arguments.Parameters = append(old.Admission.Workflow.Spec.Arguments.Parameters, wf.Parameter{Name: name, Value: wf.AnyStringPtr(value)})
	}
	r.Original = &old
	newer := old.Clone()
	newer.ID, newer.Sequence = "failed-rerun", 2
	_, err = app.VerifiedReleaseFacts(t.Context(), r, workflowpolicy.ReleaseFile, releaseHistory{newer, old})
	expectRefusal(t, err, "release_rerun")
}
