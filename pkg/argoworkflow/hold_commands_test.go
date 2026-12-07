package argoworkflow

import (
	"github.com/oberthci/oberth/internal/admissioncontract"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestAssistCommandEligibilityDependsOnDeclaredInputs(t *testing.T) {
	t.Parallel()
	for _, command := range [][]string{{"bash", "-c"}, {"/usr/bin/env", "bash", "-c"}, {"/usr/bin/env"}} {
		for _, kind := range []string{"container", "script"} {
			for _, secret := range []bool{false, true} {
				w := simpleWorkflow()
				leaf := &w.Spec.Templates[0]
				leaf.Container.Command = command
				leaf.Container.Args = []string{"exit 7"}
				leaf.Volumes = []core.Volume{{Name: "work", VolumeSource: core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{}}}}
				leaf.Container.VolumeMounts = []core.VolumeMount{{Name: "work", MountPath: "/work"}}
				if secret {
					leaf.Metadata = wf.Metadata{Annotations: map[string]string{SecretPathsAnnotation: `["tools/token"]`}}
				}
				if kind == "script" {
					leaf.Script = &wf.ScriptTemplate{Container: *leaf.Container, Source: "exit 7"}
					leaf.Container = nil
				}
				entry := holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0]
				if entry.HoldEligible == secret || secret && entry.UnarmedReason() != "not armed: reads a secret" {
					t.Fatalf("command=%q kind=%s secret=%v: %+v", command, kind, secret, entry)
				}
			}
		}
	}
}

func TestHoldSharedUseHasBoundedUnarmedReason(t *testing.T) {
	reason := holdUseRefusal(map[string]bool{"": true, holdLoop: true})
	entry := admissioncontract.PlanEntry{HoldRefusal: admissioncontract.HoldRefusal(reason)}
	if got := entry.UnarmedReason(); got != "not armed: shared with ineligible use" {
		t.Fatal(got)
	}
}

func TestHoldRetryPolicyDecisionIgnoresErrorRetryBudget(t *testing.T) {
	for _, policy := range []wf.RetryPolicy{wf.RetryPolicyOnError} {
		for _, strategy := range []*wf.RetryStrategy{{RetryPolicy: policy}, {RetryPolicy: policy, Expression: "true"}, {RetryPolicy: policy, Limit: new(intstr.FromString("{{inputs.parameters.limit}}"))}} {
			if reason := holdRetryRefusal(strategy); reason != "" {
				t.Fatal(strategy, reason)
			}
		}
	}
	if reason := holdRetryRefusal(&wf.RetryStrategy{Expression: "true"}); reason != "has unresolved retry limit" {
		t.Fatal("expression-only policy must use Argo's Always default", reason)
	}
	w := holdInvocationWorkflow("dag")
	w.Spec.Templates[1].RetryStrategy = &wf.RetryStrategy{RetryPolicy: "Unrecognized"}
	entry := holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0]
	if entry.HoldEligible || entry.UnarmedReason() != "not armed: has unsupported retry policy" {
		t.Fatal("unknown group retry allowed", entry)
	}
}
