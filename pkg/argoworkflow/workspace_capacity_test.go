package argoworkflow

import (
	"context"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"strings"
	"testing"
)

func TestWorkspaceRefusalNamesOversizedStepAndQuantities(t *testing.T) {
	for _, bound := range []bool{false, true} {
		t.Run(map[bool]string{false: "unbound", true: "bound"}[bound], func(t *testing.T) {
			w := placementWorkflow()
			w.Spec.Templates[1].Container.Resources.Requests[core.ResourceMemory] = resource.MustParse("9280Mi")
			hooks := identityHooks()
			nodes := []*core.Node{placementNode("node-a", "10", "8769Mi")}
			hooks.PlacementNodes = func() []*core.Node { return nodes }
			policy := submitPolicy()
			if bound {
				nodes = append(nodes, placementNode("node-b", "10", "60Gi"))
				workspaceCache(w, "cache")
				// Only the small first consumer mounts this cache; the later step is oversized.
				mounts := w.Spec.Templates[1].Container.VolumeMounts
				w.Spec.Templates[1].Container.VolumeMounts = mounts[:len(mounts)-1]
				w.Spec.Templates[0].Container.VolumeMounts = append(w.Spec.Templates[0].Container.VolumeMounts, mounts[len(mounts)-1])
				policy.PVCClaims = map[string]bool{"cache": true}
				hooks.BoundVolume = func(context.Context, string) (*core.PersistentVolume, error) {
					return workspacePV("cache-volume", "node-a"), nil
				}
			}
			_, err := prepareFixture(t.Context(), requestFor(t, w), policy, hooks)
			if err == nil {
				t.Fatal("undersized workspace admitted")
			}
			for _, want := range []string{"large", "node-a: memory 9280Mi > 8769Mi allocatable"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatal(want, err)
				}
			}
			nodes[0].Status.Allocatable[core.ResourceMemory] = resource.MustParse("9280Mi")
			if _, err = prepareFixture(t.Context(), requestFor(t, w), policy, hooks); err != nil {
				t.Fatal("exact fit refused", err)
			}
		})
	}
}
