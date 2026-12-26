package argoworkflow

import (
	"context"
	"fmt"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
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

func TestWorkspaceSharedCacheReportsEachShortfallOnce(t *testing.T) {
	for _, count := range []int{1, 4, 8, 16} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			w := placementWorkflow()
			workspaceCache(w, "cache")
			w.Spec.Templates[1].Container.Resources.Requests[core.ResourceMemory] = resource.MustParse("9280Mi")
			for i := 1; i < count; i++ {
				next := w.Spec.Templates[1].DeepCopy()
				next.Name = fmt.Sprintf("build-%02d", i)
				w.Spec.Templates = append(w.Spec.Templates, *next)
				w.Spec.Templates[2].Steps = append(w.Spec.Templates[2].Steps, wf.ParallelSteps{Steps: []wf.WorkflowStep{{Name: next.Name, Template: next.Name}}})
			}
			policy := submitPolicy()
			policy.PVCClaims = map[string]bool{"cache": true}
			hooks := identityHooks()
			nodes := []*core.Node{placementNode("node-a", "10", "8769Mi"), placementNode("node-b", "10", "60Gi")}
			hooks.PlacementNodes = func() []*core.Node { return nodes }
			hooks.BoundVolume = func(context.Context, string) (*core.PersistentVolume, error) {
				return workspacePV("cache-volume", "node-a"), nil
			}
			_, err := prepareFixture(t.Context(), requestFor(t, w), policy, hooks)
			if err == nil {
				t.Fatal("expected pinned volume refusal")
			}
			msg := err.Error()
			rows := strings.Count(msg, "node-a: memory 9280Mi > 8769Mi allocatable")
			t.Logf("distinct steps=%d diagnostic copies=%d message bytes=%d", count, rows, len(msg))
			if bindings := strings.Count(msg, "claim cache, volume cache-volume"); bindings != count {
				t.Fatalf("lost a binding, got %d for %d steps: %s", bindings, count, msg)
			}
			if rows != count {
				t.Errorf("got %d shortfalls for %d oversized steps", rows, count)
			}
			nodes[0].Status.Allocatable[core.ResourceMemory] = resource.MustParse("9280Mi")
			if _, err = prepareFixture(t.Context(), requestFor(t, w), policy, hooks); err != nil {
				t.Fatal("exact fit", err)
			}
		})
	}
}

func TestWorkspaceShortfallKeepsEachClaimAndEachPinnedNode(t *testing.T) {
	w := separateBoundClaims(true)
	workspaceCache(w, "tools")
	w.Spec.Templates[1].Container.Resources.Requests[core.ResourceMemory] = resource.MustParse("9280Mi")
	policy := submitPolicy()
	policy.PVCClaims = map[string]bool{"cache": true, "artifacts": true, "tools": true}
	hooks := identityHooks()
	nodes := []*core.Node{placementNode("node-a", "10", "8769Mi"), placementNode("node-b", "10", "8769Mi"), placementNode("node-c", "10", "60Gi")}
	hooks.PlacementNodes = func() []*core.Node { return nodes }
	hooks.BoundVolume = func(_ context.Context, claim string) (*core.PersistentVolume, error) {
		node := "node-b"
		if claim == "cache" {
			node = "node-a"
		}
		return workspacePV(claim+"-volume", node), nil
	}
	var previous string
	for range 2 {
		_, err := prepareFixture(t.Context(), requestFor(t, w), policy, hooks)
		if err == nil {
			t.Fatal("undersized pinned nodes admitted")
		}
		msg := err.Error()
		for _, want := range []string{"claim cache,", "claim artifacts,", "claim tools,", "node-a: memory 9280Mi", "node-b: memory 9280Mi"} {
			if strings.Count(msg, want) != 1 {
				t.Errorf("expected exactly one %q in %s", want, msg)
			}
		}
		if previous != "" && msg != previous {
			t.Fatalf("node order changed refusal: %q, %q", previous, msg)
		}
		previous = msg
		nodes[0], nodes[1] = nodes[1], nodes[0]
	}
}
