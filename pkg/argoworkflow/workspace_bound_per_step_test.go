package argoworkflow

import (
	"context"
	"errors"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	argoutil "github.com/argoproj/argo-workflows/v4/workflow/util"
	core "k8s.io/api/core/v1"
	"k8s.io/component-helpers/scheduling/corev1/nodeaffinity"
)

// cache on node-a for the small step, artifacts on node-b for the large step;
// sharedWorkVolume also mounts the run's work volume in both steps.
func separateBoundClaims(sharedWorkVolume bool) *wf.Workflow {
	w := placementWorkflow()
	if !sharedWorkVolume {
		w.Spec.VolumeClaimTemplates = nil
		w.Spec.Templates[0].Container.VolumeMounts, w.Spec.Templates[1].Container.VolumeMounts = nil, nil
	}
	for i, claim := range []string{"cache", "artifacts"} {
		w.Spec.Volumes = append(w.Spec.Volumes, core.Volume{Name: claim, VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: claim}}})
		w.Spec.Templates[i].Container.VolumeMounts = append(w.Spec.Templates[i].Container.VolumeMounts, core.VolumeMount{Name: claim, MountPath: "/" + claim})
	}
	return w
}

// Each step's bound claims are checked alone; unknown bindings, including claim
// templates, impose no pin. A node below the run's largest request still refuses.
func TestWorkspacePlacementSeparateClaimsStillRequireRunSize(t *testing.T) {
	for _, tc := range []struct {
		sharedWorkVolume bool
		cpuA             string
		refuse           bool
	}{{false, "10", false}, {true, "10", false}, {false, "2", true}} {
		w := separateBoundClaims(tc.sharedWorkVolume)
		policy := submitPolicy()
		policy.PVCClaims = map[string]bool{"cache": true, "artifacts": true}
		nodes := []*core.Node{placementNode("node-a", tc.cpuA, "16Gi"), placementNode("node-b", "10", "16Gi")}
		hooks := identityHooks()
		hooks.PlacementNodes = func() []*core.Node { return nodes }
		hooks.BoundVolume = func(_ context.Context, claim string) (*core.PersistentVolume, error) {
			return workspacePV(claim+"-volume", map[string]string{"cache": "node-a", "artifacts": "node-b"}[claim]), nil
		}
		p, err := prepareFixture(t.Context(), requestFor(t, w), policy, hooks)
		var refused *AdmissionError
		if tc.refuse != errors.As(err, &refused) || !tc.refuse && err != nil {
			t.Fatalf("%+v: %v", tc, err)
		}
		if tc.refuse {
			if refused.Findings[0].Code != "workspace_volumes" {
				t.Fatal(refused.Findings)
			}
			continue
		}
		// The size-only placement keeps both claim nodes for their own steps.
		pod, err := argoutil.ApplyPodSpecPatch(core.PodSpec{}, p.View().Workflow.Spec.PodSpecPatch)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range nodes {
			if ok, _ := nodeaffinity.GetRequiredNodeAffinity(&core.Pod{Spec: *pod}).Match(n); !ok {
				t.Fatal("per-step claim node excluded", n.Name)
			}
		}
	}
}
