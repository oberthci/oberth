package argoworkflow

import (
	"context"
	"errors"
	"testing"

	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// cache on node-a (step 0), artifacts on node-b (step 1), and one more named
// claim "shared" in both steps, bound to shared (nil: no binding read).
func prepareSharedBoundClaim(t *testing.T, shared *core.PersistentVolume) error {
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
	if shared != nil {
		hooks.BoundVolume = func(_ context.Context, claim string) (*core.PersistentVolume, error) {
			if claim == "shared" {
				return shared, nil
			}
			return workspacePV(claim+"-volume", map[string]string{"cache": "node-a", "artifacts": "node-b"}[claim]), nil
		}
	}
	_, err := prepareFixture(t.Context(), requestFor(t, w), policy, hooks)
	return err
}

func TestWorkspacePlacementWithoutBindingReaderAdmits(t *testing.T) {
	if err := prepareSharedBoundClaim(t, nil); err != nil {
		t.Fatal("size-only placement without binding reader refused:", err)
	}
}

func TestWorkspacePlacementSharedUnpinnedClaimAdmits(t *testing.T) {
	// No node affinity: network storage.
	if err := prepareSharedBoundClaim(t, &core.PersistentVolume{ObjectMeta: meta.ObjectMeta{Name: "shared-volume"}}); err != nil {
		t.Fatal("feasible run refused:", err)
	}
}

// A volume reachable from both nodes (a regional disk) does not join the steps:
// each step has a node for its own bound claims. Bound to node-a only, it refuses step 1
// (artifacts on node-b).
func TestWorkspacePlacementChecksBoundClaimsPerStep(t *testing.T) {
	for _, tc := range []struct {
		nodes  []string
		refuse bool
	}{{[]string{"node-a", "node-b"}, false}, {[]string{"node-a"}, true}} {
		pv := &core.PersistentVolume{ObjectMeta: meta.ObjectMeta{Name: "shared-volume"}, Spec: core.PersistentVolumeSpec{NodeAffinity: &core.VolumeNodeAffinity{Required: &core.NodeSelector{NodeSelectorTerms: []core.NodeSelectorTerm{{MatchExpressions: []core.NodeSelectorRequirement{{Key: "kubernetes.io/hostname", Operator: core.NodeSelectorOpIn, Values: tc.nodes}}}}}}}}
		err := prepareSharedBoundClaim(t, pv)
		var refused *AdmissionError
		if tc.refuse != errors.As(err, &refused) || !tc.refuse && err != nil {
			t.Fatalf("%+v: %v", tc, err)
		}
	}
}
