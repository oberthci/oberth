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

func TestSuffixedReleaseVersionFloorAndReuse(t *testing.T) {
	for _, tc := range []struct {
		proposed, known string
		newer           bool
	}{
		{"v1.2.3-r1", "v1.2.3", true}, {"v1.2.3", "v1.2.3-r1", false},
		{"v1.2.3-r10", "v1.2.3-r2", true}, {"v1.2.3-r2", "v1.2.3-r10", false},
		{"v1.2.3", "v1.2.3-rc.2", true}, {"v1.2.3-rc.2", "v1.2.3", false},
		{"v1.2.3-rc.10", "v1.2.3-rc.2", true}, {"v1.2.3-rc.2", "v1.2.3-rc.10", false},
		{"v1.2.4-rc.1", "v1.2.3-r99", true}, {"v1.2.3-r2", "v1.2.3-r2", false},
		{"v1.2.3-rc.2", "v1.2.3-rc.2", false},
		{"v5.15.221-r2", "v6.12.111-r4", true}, {"v5.15.221-rc.2", "v6.12.111", true},
		{"v5.15.221", "v5.16.0", true}, {"v5.15.221", "v5.150.1", true},
		{"v5.15.221-r2", "v5.15.222-rc.1", false}, {"v5.15.222-rc.1", "v5.15.221-r99", true},
	} {
		for _, status := range []stepmodel.RunStatus{stepmodel.RunQueued, stepmodel.RunRunning, stepmodel.RunPassed, stepmodel.RunFailed, stepmodel.RunCancelled} {
			t.Run(tc.proposed+"/"+tc.known+"/"+string(status), func(t *testing.T) {
				r, h := releaseRequest(), buildHistory()
				r.Ref.Name = "refs/tags/" + tc.proposed
				old := stateport.Run{RunSummary: stepmodel.RunSummary{ID: "release", Repo: r.Repository, Ref: "refs/tags/" + tc.known, Status: status}, Origin: model.RunOrigin{RunCause: model.RunCause{Trigger: model.TriggerTag}}, Sequence: 2, Release: true}
				_, err := app.VerifiedReleaseFacts(t.Context(), r, workflowpolicy.ReleaseFile, append(releaseHistory{old}, h...))
				switch {
				case !tc.newer && (status == stepmodel.RunQueued || status == stepmodel.RunRunning || status == stepmodel.RunPassed):
					expectRefusal(t, err, "release_old")
				case tc.known == tc.proposed:
					expectRefusal(t, err, "release_used")
				case err != nil:
					t.Fatal(err)
				}
			})
		}
	}
}

func TestCISuffixTagHasNoReleaseVersionToReuse(t *testing.T) {
	for _, version := range []string{"v6.12.111-r4", "v5.15.221-r2", "v2.0.0-rc.2"} {
		t.Run(version, func(t *testing.T) {
			r, h := releaseRequest(), buildHistory()
			r.Ref.Name = "refs/tags/" + version
			old := h[0].Clone()
			old.ID, old.Ref, old.Sequence, old.Origin.Trigger = "old-ci", r.Ref.Name, 2, model.TriggerTag
			facts, err := app.VerifiedReleaseFacts(t.Context(), r, workflowpolicy.ReleaseFile, append(releaseHistory{old}, h...))
			if err != nil || facts.Version != version {
				t.Fatal("CI-only tag could not enter release", facts, err)
			}
		})
	}
}

func TestSuffixedReleaseRerunKeepsFactsAndCurrentFloor(t *testing.T) {
	for _, tc := range []struct{ tag, newer string }{{"v1.2.3-r2", "v1.2.3-r10"}, {"v1.2.3-rc.2", "v1.2.3"}} {
		r, history := releaseRequest(), buildHistory()
		r.Ref.Name = "refs/tags/" + tc.tag
		facts, err := app.VerifiedReleaseFacts(t.Context(), r, workflowpolicy.ReleaseFile, history)
		if err != nil {
			t.Fatal(err)
		}
		old := stateport.Run{RunSummary: stepmodel.RunSummary{ID: "failed-release", Repo: r.Repository, Ref: r.Ref.Name, Status: stepmodel.RunFailed}, Release: true, Sequence: 2, Origin: model.RunOrigin{RunCause: model.RunCause{Trigger: model.TriggerTag}}, Admission: admissioncontract.PreparedView{Workflow: &wf.Workflow{}, Repository: r.Repository, Ref: r.Ref.Name, ObjectSHA: r.Ref.ObjectSHA, CommitSHA: r.Ref.CommitSHA, Trigger: r.Trigger, SelectedFile: workflowpolicy.ReleaseFile}}
		for name, value := range facts.Parameters() {
			old.Admission.Workflow.Spec.Arguments.Parameters = append(old.Admission.Workflow.Spec.Arguments.Parameters, wf.Parameter{Name: name, Value: wf.AnyStringPtr(value)})
		}
		r.Original = &old
		got, err := app.VerifiedReleaseFacts(t.Context(), r, workflowpolicy.ReleaseFile, releaseHistory{old})
		if err != nil || got != facts {
			t.Fatal("suffix rerun lost its facts", got, err)
		}
		newer := old.Clone()
		newer.ID, newer.Ref, newer.Status, newer.Sequence = "newer", "refs/tags/"+tc.newer, stepmodel.RunRunning, 3
		_, err = app.VerifiedReleaseFacts(t.Context(), r, workflowpolicy.ReleaseFile, releaseHistory{newer, old})
		expectRefusal(t, err, "release_old")
	}
}
