package argojob_test

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	core "k8s.io/api/core/v1"
)

func TestConditionedProjectionUsesSeparatePrincipal(t *testing.T) {
	for _, delivered := range []bool{false, true} {
		w := secretWorkflow()
		for _, i := range []int{1, 2} {
			leaf := &w.Spec.Templates[i]
			leaf.Metadata.Annotations = nil
			leaf.Container.Command = []string{"true"}
			leaf.Volumes = []core.Volume{{Name: "identity", VolumeSource: core.VolumeSource{Projected: &core.ProjectedVolumeSource{Sources: []core.VolumeProjection{{ServiceAccountToken: &core.ServiceAccountTokenProjection{Audience: "publisher", Path: "identity", ExpirationSeconds: new(int64(600))}}}}}}}
			leaf.Container.VolumeMounts = []core.VolumeMount{{Name: "identity", MountPath: "/identity", ReadOnly: true}}
		}
		conditioned := selectedGrant()
		conditioned.Kind, conditioned.Path, conditioned.Audience, conditioned.DefaultBranchOnly = "identity", "identity", "publisher", true
		ordinary := conditioned
		ordinary.Step, ordinary.DefaultBranchOnly = "plain", false
		if !delivered {
			conditioned.State, conditioned.WithheldReason = admissioncontract.StateUnknown, admissioncontract.CredentialWithheldReason
		}
		p, err := prepareSelectedSecrets(t, w, []admissioncontract.GrantEvidence{conditioned, ordinary}, argoworkflow.Policy{})
		if err != nil {
			t.Fatal(err)
		}
		assertConditionedProjection(t, p.View().Workflow, delivered)
	}
}

func assertConditionedProjection(t *testing.T, w *wf.Workflow, delivered bool) {
	t.Helper()
	a, b := w.Spec.Templates[1], w.Spec.Templates[2]
	if b.ServiceAccountName != account(t, identityname.PipelineCI, "") || b.Volumes[0].Projected == nil {
		t.Fatal("ordinary audience lost its principal")
	}
	if delivered {
		if a.ServiceAccountName != account(t, identityname.StepCIDefault, "private") || a.ServiceAccountName == b.ServiceAccountName || a.Volumes[0].Projected == nil {
			t.Fatal("conditioned audience shares the ordinary principal")
		}
	} else if a.Volumes[0].Projected != nil || a.Volumes[0].EmptyDir == nil || a.ServiceAccountName == account(t, identityname.StepCIDefault, "private") {
		t.Fatal("branch obtained the conditioned identity")
	}
}

func TestConditionedSecretSelectsSeparateAccountWithSibling(t *testing.T) {
	w := secretWorkflow()
	w.Spec.Templates[1].Metadata.Annotations[argoworkflow.SecretPathsAnnotation] = "public/key,public/sibling"
	conditioned := selectedGrant()
	conditioned.DefaultBranchOnly = true
	ordinary := selectedGrant()
	ordinary.Path = "public/sibling"
	for _, delivered := range []bool{false, true} {
		g := conditioned
		if !delivered {
			g.State, g.WithheldReason = admissioncontract.StateUnknown, admissioncontract.CredentialWithheldReason
		}
		p, err := prepareSelectedSecrets(t, w, []admissioncontract.GrantEvidence{g, ordinary}, argoworkflow.Policy{})
		if err != nil {
			t.Fatal(err)
		}
		leaf := p.View().Workflow.Spec.Templates[1]
		kind := identityname.StepCI
		if delivered {
			kind = identityname.StepCIDefault
		}
		if leaf.ServiceAccountName != account(t, kind, "private") {
			t.Fatal("conditioned path shares a branch store account")
		}
		_, paths := secretEnvironment(t, leaf.Container.Env)
		if len(paths) != 1+map[bool]int{true: 1}[delivered] {
			t.Fatal("wrong delivered paths")
		}
	}
}
