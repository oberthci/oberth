package argoworkflow

import (
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	core "k8s.io/api/core/v1"
)

func TestScheduleNotifySealsOneFileOutput(t *testing.T) {
	w := reportWorkflow()
	leaf := &w.Spec.Templates[0]
	leaf.Metadata.Annotations = nil
	leaf.Container.Env = []core.EnvVar{{Name: "TOKEN", ValueFrom: &core.EnvVarSource{SecretKeyRef: &core.SecretKeySelector{LocalObjectReference: core.LocalObjectReference{Name: "auth"}, Key: "key"}}}}
	r := requestFor(t, w)
	r.Mode, r.Trigger, r.ScheduleEntry, r.RunID = admissioncontract.ModeInspect, model.TriggerSchedule, "nightly", ""
	r.IdentityRequest.Mode = r.Mode
	r.SelectedFile, r.ScheduleFileSet = ".oberth/night.yaml", true
	r.SourceReceipt.File = r.SelectedFile
	r.Grants = []admissioncontract.GrantEvidence{clusterGrant("*", "cluster-secret", "auth")}
	plain, err := Prepare(t.Context(), r, Policy{}, identityHooks())
	if err != nil {
		t.Fatal(err)
	}
	r.Notify = model.ScheduleNotify{IssueOnFailure: true, Step: "main", Parameter: "journey"}
	p, err := Prepare(t.Context(), r, Policy{}, identityHooks())
	if err != nil {
		t.Fatal(err)
	}
	if p.View().Digest == plain.View().Digest || p.View().SpecDigest != plain.View().SpecDigest {
		t.Fatal("notify must bind the admission without rewriting the workflow")
	}
	bad := r
	bad.SelectedFile = ".oberth/build.yaml"
	_, err = Prepare(t.Context(), bad, Policy{}, identityHooks())
	requireCode(t, err, "schedule_notify")
	for _, notify := range []model.ScheduleNotify{{Step: "absent", Parameter: "journey"}, {Step: "main", Parameter: "absent"}} {
		bad = r
		bad.Notify = notify
		_, err = Prepare(t.Context(), bad, Policy{}, identityHooks())
		requireCode(t, err, "schedule_outcome")
	}
}

func TestScheduleOutcomeCannotDefaultToSuccess(t *testing.T) {
	w := reportWorkflow()
	leaf := &w.Spec.Templates[0]
	leaf.Metadata.Annotations = nil
	leaf.Outputs.Parameters[0].ValueFrom.Default = wf.AnyStringPtr("ran")
	r := requestFor(t, w)
	r.Mode, r.IdentityRequest.Mode = admissioncontract.ModeInspect, admissioncontract.ModeInspect
	r.Trigger, r.ScheduleEntry, r.RunID = model.TriggerSchedule, "nightly", ""
	r.SelectedFile, r.ScheduleFileSet = ".oberth/night.yaml", true
	r.SourceReceipt.File = r.SelectedFile
	r.Notify = model.ScheduleNotify{Step: "main", Parameter: "journey"}
	_, err := Prepare(t.Context(), r, Policy{}, identityHooks())
	requireCode(t, err, "schedule_outcome")
}
