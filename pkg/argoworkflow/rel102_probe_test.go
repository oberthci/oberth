package argoworkflow

import (
	"context"
	"testing"

	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// cache on node-a (step 0), artifacts on node-b (step 1), and one more named
// claim "shared" whose PV has no node affinity (network storage) in both steps.
func rel102Probe(t *testing.T, withHook bool) error {
	w := separateBoundClaims(false)
	w.Spec.Volumes = append(w.Spec.Volumes, core.Volume{Name: "shared", VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: "shared"}}})
	for i := 0; i < 2; i++ {
		w.Spec.Templates[i].Container.VolumeMounts = append(w.Spec.Templates[i].Container.VolumeMounts, core.VolumeMount{Name: "shared", MountPath: "/shared"})
	}
	policy := submitPolicy()
	policy.PVCClaims = map[string]bool{"cache": true, "artifacts": true, "shared": true}
	nodes := []*core.Node{placementNode("node-a", "10", "16Gi"), placementNode("node-b", "10", "16Gi")}
	hooks := identityHooks()
	hooks.PlacementNodes = func() []*core.Node { return nodes }
	if withHook {
		hooks.BoundVolume = func(_ context.Context, claim string) (*core.PersistentVolume, error) {
			if claim == "shared" {
				return &core.PersistentVolume{ObjectMeta: meta.ObjectMeta{Name: "shared-volume"}}, nil
			}
			return workspacePV(claim+"-volume", map[string]string{"cache": "node-a", "artifacts": "node-b"}[claim]), nil
		}
	}
	_, err := prepareFixture(t.Context(), requestFor(t, w), policy, hooks)
	return err
}

func TestREL102SizeOnlyPlacementAdmits(t *testing.T) {
	if err := rel102Probe(t, false); err != nil {
		t.Fatal("v0.30.80 rule (no binding read) refused:", err)
	}
}

func TestREL102LinkThroughUnpinnedClaim(t *testing.T) {
	if err := rel102Probe(t, true); err != nil {
		t.Fatal("feasible run refused:", err)
	}
}
