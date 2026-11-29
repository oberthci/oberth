package argojob_test

import (
	"fmt"
	"slices"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	core "k8s.io/api/core/v1"
)

func TestConditionedIdentityWinsOverOrdinaryOverlap(t *testing.T) {
	for _, conditioned := range []string{"private", "*"} {
		for _, delivered := range []bool{false, true} {
			for _, reverse := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/delivered=%t/reverse=%t", conditioned, delivered, reverse), func(t *testing.T) {
					assertOverlappingIdentity(t, conditioned, [2]bool{delivered, reverse})
				})
			}
		}
	}
}

func assertOverlappingIdentity(t *testing.T, conditionedStep string, mode [2]bool) {
	t.Helper()
	w := overlappingIdentityWorkflow()
	grants := overlappingIdentityGrants(conditionedStep, mode)
	p, err := prepareSelectedSecrets(t, w, grants, argoworkflow.Policy{})
	if err != nil {
		t.Fatal("overlapping identity grants prevented admission", err)
	}
	for _, i := range []int{1, 2} {
		leaf := p.View().Workflow.Spec.Templates[i]
		active := mode[0] && (i == 1 || conditionedStep == "*")
		want := account(t, identityname.PipelineCI, "")
		if active {
			want = account(t, identityname.StepCIDefault, conditionedStep)
		}
		if leaf.ServiceAccountName != want {
			t.Fatal("overlap reused an ordinary identity principal", leaf.ServiceAccountName, want)
		}
		withheld := !mode[0] && conditionedStep == "*" && i == 1
		if (leaf.Volumes[0].Projected == nil) != withheld {
			t.Fatal("overlap lost the independently approved projection")
		}
	}
}

func overlappingIdentityWorkflow() *wf.Workflow {
	w := secretWorkflow()
	for _, i := range []int{1, 2} {
		leaf := &w.Spec.Templates[i]
		leaf.Metadata.Annotations = nil
		leaf.Container.Command = []string{"true"}
		leaf.Volumes = []core.Volume{{Name: "identity", VolumeSource: core.VolumeSource{Projected: &core.ProjectedVolumeSource{Sources: []core.VolumeProjection{{ServiceAccountToken: &core.ServiceAccountTokenProjection{Audience: "publisher", Path: "identity", ExpirationSeconds: new(int64(600))}}}}}}}
		leaf.Container.VolumeMounts = []core.VolumeMount{{Name: "identity", MountPath: "/identity", ReadOnly: true}}
	}
	return w
}

func overlappingIdentityGrants(conditionedStep string, mode [2]bool) []admissioncontract.GrantEvidence {
	conditioned := selectedGrant()
	conditioned.Kind, conditioned.Path, conditioned.Audience, conditioned.Step = "identity", "identity", "publisher", conditionedStep
	conditioned.DefaultBranchOnly = true
	ordinary := conditioned
	ordinary.DefaultBranchOnly, ordinary.Step = false, "*"
	if conditionedStep == "*" {
		ordinary.Step = "plain"
	}
	if !mode[0] {
		conditioned.State, conditioned.WithheldReason = admissioncontract.StateUnknown, admissioncontract.CredentialWithheldReason
	}
	grants := []admissioncontract.GrantEvidence{ordinary, conditioned}
	if mode[1] {
		slices.Reverse(grants)
	}
	return grants
}
