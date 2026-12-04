package argoworkflow

import (
	"reflect"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	core "k8s.io/api/core/v1"
)

func TestRepeatedVolumeTemplateRetainsNamedGrants(t *testing.T) {
	for _, kind := range []string{"public", "configmap", "device"} {
		t.Run(kind, func(t *testing.T) {
			w := holdInvocationWorkflow("dag")
			leaf, group := &w.Spec.Templates[0], &w.Spec.Templates[1]
			w.Spec.Volumes = []core.Volume{{Name: "shared", VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: "cache"}}}}
			leaf.Container.VolumeMounts = []core.VolumeMount{{Name: "shared", MountPath: "/cache"}}
			group.DAG.Tasks = append(group.DAG.Tasks, wf.DAGTask{Name: "second", Template: leaf.Name, Dependencies: []string{"build"}})
			grants := []admissioncontract.GrantEvidence{}
			switch kind {
			case "configmap":
				leaf.Container.EnvFrom = []core.EnvFromSource{{ConfigMapRef: &core.ConfigMapEnvSource{LocalObjectReference: core.LocalObjectReference{Name: "public-config"}}}}
				grants = append(grants, clusterGrant(leaf.Name, kind, "public-config"))
			case "device":
				leaf.Container.Resources = deviceResources("both")
				grants = append(grants, deviceGrantFor(leaf.Name))
			}
			r := requestFor(t, w)
			r.Grants = grants
			policy := Policy{PVCClaims: map[string]bool{"cache": true}}
			// No native transform is installed, as when assist is off.
			prepared, err := Prepare(t.Context(), r, policy, identityHooks())
			if err != nil {
				t.Fatal("ordinary repeated template with exact grants refused", err)
			}
			calls := prepared.View().Workflow.Spec.Templates[1].DAG.Tasks
			for _, call := range calls {
				if call.Template != leaf.Name || call.Inline != nil {
					t.Fatal("admission inlined a named template", call)
				}
			}
			before := w.Spec.DeepCopy()
			g := newGraph(t.Context(), w, r, policy)
			g.build()
			if !reflect.DeepEqual(before, &w.Spec) {
				t.Fatal("building the hold graph changed the submitted spec")
			}
		})
	}
}
