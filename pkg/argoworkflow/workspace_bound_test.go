package argoworkflow

import (
	"context"
	"errors"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	argoutil "github.com/argoproj/argo-workflows/v4/workflow/util"
	"github.com/oberthci/oberth/internal/publicerr"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/component-helpers/scheduling/corev1/nodeaffinity"
)

func workspaceCache(w *wf.Workflow, claim string) {
	w.Spec.Volumes = append(w.Spec.Volumes, core.Volume{Name: claim, VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: claim}}})
	w.Spec.Templates[1].Container.VolumeMounts = append(w.Spec.Templates[1].Container.VolumeMounts, core.VolumeMount{Name: claim, MountPath: "/" + claim})
}
func workspacePV(volume, node string) *core.PersistentVolume {
	return &core.PersistentVolume{ObjectMeta: meta.ObjectMeta{Name: volume}, Spec: core.PersistentVolumeSpec{NodeAffinity: &core.VolumeNodeAffinity{Required: &core.NodeSelector{NodeSelectorTerms: []core.NodeSelectorTerm{{MatchFields: []core.NodeSelectorRequirement{{Key: "metadata.name", Operator: core.NodeSelectorOpIn, Values: []string{node}}}}}}}}}
}
func TestWorkspacePlacementUsesPreboundCache(t *testing.T) {
	w := placementWorkflow()
	workspaceCache(w, "cache")
	nodes := []*core.Node{placementNode("node-a", "10", "16Gi"), placementNode("node-b", "10", "16Gi")}
	policy := submitPolicy()
	policy.PVCClaims = map[string]bool{"cache": true}
	hooks := identityHooks()
	hooks.PlacementNodes = func() []*core.Node { return nodes }
	pv := workspacePV("cache-volume", "node-b")
	reads := 0
	hooks.BoundVolume = func(_ context.Context, claim string) (*core.PersistentVolume, error) {
		reads++
		if claim != "cache" {
			t.Fatal("per-run claim read", claim)
		}
		return pv, nil
	}
	p, err := prepareFixture(t.Context(), requestFor(t, w), policy, hooks)
	if err != nil {
		t.Fatal(err)
	}
	if reads != 1 {
		t.Fatal("claim read repeatedly", reads)
	}
	pod, err := argoutil.ApplyPodSpecPatch(core.PodSpec{}, p.View().Workflow.Spec.PodSpecPatch)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes {
		ok, err := nodeaffinity.GetRequiredNodeAffinity(&core.Pod{Spec: *pod}).Match(n)
		if err != nil || ok != (n.Name == "node-b") {
			t.Fatal("first work volume can bind away from cache", n.Name, ok, err)
		}
	}
	// Removing the binding restores both fitting nodes.
	hooks.BoundVolume = func(context.Context, string) (*core.PersistentVolume, error) { return nil, nil }
	p, err = prepareFixture(t.Context(), requestFor(t, w), policy, hooks)
	if err != nil {
		t.Fatal(err)
	}
	pod, err = argoutil.ApplyPodSpecPatch(core.PodSpec{}, p.View().Workflow.Spec.PodSpecPatch)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes {
		if ok, _ := nodeaffinity.GetRequiredNodeAffinity(&core.Pod{Spec: *pod}).Match(n); !ok {
			t.Fatal("unbound cache restricted placement", n.Name)
		}
	}
}

func TestWorkspacePlacementRefusesDisjointBoundVolumes(t *testing.T) {
	w := placementWorkflow()
	workspaceCache(w, "cache")
	workspaceCache(w, "artifacts")
	policy := submitPolicy()
	policy.PVCClaims = map[string]bool{"cache": true, "artifacts": true}
	hooks := identityHooks()
	hooks.PlacementNodes = func() []*core.Node {
		return []*core.Node{placementNode("node-a", "10", "16Gi"), placementNode("node-b", "10", "16Gi")}
	}
	hooks.BoundVolume = func(_ context.Context, claim string) (*core.PersistentVolume, error) {
		node := "node-a"
		if claim == "cache" {
			node = "node-b"
		}
		return workspacePV(claim+"-volume", node), nil
	}
	_, err := prepareFixture(t.Context(), requestFor(t, w), policy, hooks)
	var refused *AdmissionError
	if !errors.As(err, &refused) || len(refused.Findings) != 2 {
		t.Fatal("conflicting bindings admitted", err)
	}
	for _, want := range []string{"cache", "artifacts", "cache-volume", "artifacts-volume", "node-a", "node-b"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatal("refusal lost binding", want, err)
		}
	}
	for _, f := range refused.Findings {
		if f.Code != "workspace_volumes" {
			t.Fatal("wrong admission catalogue entry", f)
		}
	}
}

func TestWorkspacePlacementReadsOnlyMountedReachableClaims(t *testing.T) {
	for _, mode := range []string{"unmounted", "unreachable", "shadowed"} {
		t.Run(mode, func(t *testing.T) {
			w := placementWorkflow()
			workspaceCache(w, "cache")
			switch mode {
			case "unmounted":
				w.Spec.Templates[1].Container.VolumeMounts = w.Spec.Templates[1].Container.VolumeMounts[:1]
			case "unreachable":
				unused := *w.Spec.Templates[1].DeepCopy()
				unused.Name = "unused"
				w.Spec.Templates[1].Container.VolumeMounts = w.Spec.Templates[1].Container.VolumeMounts[:1]
				w.Spec.Templates = append(w.Spec.Templates, unused)
			case "shadowed":
				w.Spec.Templates[1].Volumes = []core.Volume{{Name: "cache", VolumeSource: core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{}}}}
			}
			policy := submitPolicy()
			policy.PVCClaims = map[string]bool{"cache": true}
			hooks := identityHooks()
			hooks.PlacementNodes = func() []*core.Node { return []*core.Node{placementNode("node-a", "10", "16Gi")} }
			hooks.BoundVolume = func(context.Context, string) (*core.PersistentVolume, error) {
				t.Fatal("unmounted claim read")
				return nil, nil
			}
			if _, err := prepareFixture(t.Context(), requestFor(t, w), policy, hooks); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestWorkspacePlacementDoesNotHideBindingReadFailure(t *testing.T) {
	w := placementWorkflow()
	workspaceCache(w, "cache")
	policy := submitPolicy()
	policy.PVCClaims = map[string]bool{"cache": true}
	hooks := identityHooks()
	hooks.PlacementNodes = func() []*core.Node { return []*core.Node{placementNode("node-a", "10", "16Gi")} }
	cause := errors.New("binding reader unavailable")
	hooks.BoundVolume = func(context.Context, string) (*core.PersistentVolume, error) { return nil, cause }
	_, err := prepareFixture(t.Context(), requestFor(t, w), policy, hooks)
	var authored *AdmissionError
	if !errors.Is(err, cause) || errors.As(err, &authored) {
		t.Fatal("unread binding admitted or called an authored no-fit", err)
	}
}

func TestWorkspacePlacementDoesNotReadUngrantedClaim(t *testing.T) {
	w := placementWorkflow()
	workspaceCache(w, "cache")
	hooks := identityHooks()
	hooks.PlacementNodes = func() []*core.Node { return []*core.Node{placementNode("node-a", "10", "16Gi")} }
	hooks.BoundVolume = func(context.Context, string) (*core.PersistentVolume, error) {
		t.Fatal("ungranted claim read")
		return nil, nil
	}
	if _, err := prepareFixture(t.Context(), requestFor(t, w), submitPolicy(), hooks); err == nil {
		t.Fatal("ungranted cache admitted")
	}
}

func TestWorkspacePlacementKeepsBoundAffinityLabels(t *testing.T) {
	w := placementWorkflow()
	workspaceCache(w, "cache")
	policy := submitPolicy()
	policy.PVCClaims = map[string]bool{"cache": true}
	nodes := []*core.Node{placementNode("node-a", "10", "16Gi"), placementNode("node-b", "10", "16Gi")}
	nodes[0].Labels["zone"] = "east"
	nodes[1].Labels["zone"] = "west"
	pv := workspacePV("cache-volume", "node-b")
	pv.Spec.NodeAffinity.Required.NodeSelectorTerms[0] = core.NodeSelectorTerm{MatchExpressions: []core.NodeSelectorRequirement{{Key: "zone", Operator: core.NodeSelectorOpIn, Values: []string{"west"}}}}
	hooks := identityHooks()
	hooks.PlacementNodes = func() []*core.Node { return nodes }
	hooks.BoundVolume = func(context.Context, string) (*core.PersistentVolume, error) { return pv, nil }
	p, err := prepareFixture(t.Context(), requestFor(t, w), policy, hooks)
	if err != nil {
		t.Fatal(err)
	}
	pod, err := argoutil.ApplyPodSpecPatch(core.PodSpec{}, p.View().Workflow.Spec.PodSpecPatch)
	if err != nil {
		t.Fatal(err)
	}
	delete(nodes[1].Labels, "zone")
	if ok, _ := nodeaffinity.GetRequiredNodeAffinity(&core.Pod{Spec: *pod}).Match(nodes[1]); ok {
		t.Fatal("PV affinity lost after admission")
	}
}

func TestWorkspacePlacementRefusesBoundNodeBelowRequest(t *testing.T) {
	w := placementWorkflow()
	workspaceCache(w, "cache")
	policy := submitPolicy()
	policy.PVCClaims = map[string]bool{"cache": true}
	hooks := identityHooks()
	hooks.PlacementNodes = func() []*core.Node {
		return []*core.Node{placementNode("node-a", "2", "16Gi"), placementNode("node-b", "10", "16Gi")}
	}
	hooks.BoundVolume = func(context.Context, string) (*core.PersistentVolume, error) {
		return workspacePV("cache-volume", "node-a"), nil
	}
	_, err := prepareFixture(t.Context(), requestFor(t, w), policy, hooks)
	var refused *AdmissionError
	if !errors.As(err, &refused) || len(refused.Findings) != 1 || refused.Findings[0].Code != "workspace_volumes" || !strings.Contains(err.Error(), "node-a") {
		t.Fatal("cache node below largest request admitted", err)
	}
}

func TestWorkspacePlacementBoundVolumeNeedsNodeInventory(t *testing.T) {
	w := placementWorkflow()
	workspaceCache(w, "cache")
	policy := submitPolicy()
	policy.PVCClaims = map[string]bool{"cache": true}
	hooks := identityHooks()
	hooks.PlacementNodes = func() []*core.Node { return nil }
	hooks.BoundVolume = func(context.Context, string) (*core.PersistentVolume, error) {
		return workspacePV("cache-volume", "node-b"), nil
	}
	_, err := prepareFixture(t.Context(), requestFor(t, w), policy, hooks)
	var authored *AdmissionError
	if err == nil || errors.As(err, &authored) || publicerr.Classify(err).Code() != publicerr.Unavailable || !strings.Contains(publicerr.Classify(err).Reason(), "node inventory") {
		t.Fatal("bound volume admitted without placement evidence", err)
	}
}

func TestWorkspaceBoundRefusalNamesOnlyFailingStepClaims(t *testing.T) {
	w := separateBoundClaims(false)
	workspaceCache(w, "results")
	unused := w.Spec.Templates[2].DeepCopy()
	unused.Name = "unused"
	unused.Steps[1].Steps[0].Name = "unreachable-report"
	w.Spec.Templates[2].Steps[1].Steps[0].Name = "publish-report"
	w.Spec.Templates = append([]wf.Template{*unused}, w.Spec.Templates...)
	policy := submitPolicy()
	policy.PVCClaims = map[string]bool{"cache": true, "artifacts": true, "results": true}
	hooks := identityHooks()
	hooks.PlacementNodes = func() []*core.Node {
		return []*core.Node{placementNode("node-a", "10", "16Gi"), placementNode("node-b", "10", "16Gi"), placementNode("node-c", "10", "16Gi")}
	}
	hooks.BoundVolume = func(_ context.Context, claim string) (*core.PersistentVolume, error) {
		return workspacePV(claim+"-volume", map[string]string{"cache": "node-c", "artifacts": "node-a", "results": "node-b"}[claim]), nil
	}
	_, err := prepareFixture(t.Context(), requestFor(t, w), policy, hooks)
	var refused *AdmissionError
	if !errors.As(err, &refused) || len(refused.Findings) != 2 {
		t.Fatalf("wrong refusal scope: %v", err)
	}
	for _, want := range []string{"publish-report", `spec.templates["large"]`, "artifacts", "results", "artifacts-volume", "results-volume", "node-a", "node-b"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("missing %s: %v", want, err)
		}
	}
	for _, unwanted := range []string{"cache", "node-c", "small", "unreachable-report", `spec.templates["main"]`} {
		if strings.Contains(err.Error(), unwanted) {
			t.Fatalf("unrelated step disclosed: %v", err)
		}
	}
}
