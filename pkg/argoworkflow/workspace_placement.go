package argoworkflow

import (
	"encoding/json"
	"fmt"
	"slices"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	core "k8s.io/api/core/v1"
	resources "k8s.io/component-helpers/resource"
	"k8s.io/component-helpers/scheduling/corev1/nodeaffinity"
)

// A first consumer must not bind a workspace somewhere a later consumer cannot
// fit. Kubernetes still chooses the node and accounts for occupied resources.
func (g *graph) workspacePlacement(w *wf.Workflow, hooks admissioncontract.PrepareHooks) error {
	if !g.workspaceStorage(w) || hooks.PlacementNodes == nil {
		return nil
	}
	largest := g.workspaceRequests()
	names := []string{}
	for _, n := range hooks.PlacementNodes() {
		fits := true
		for name, request := range largest {
			if request.Cmp(n.Status.Allocatable[name]) > 0 {
				fits = false
			}
		}
		if fits && g.workspaceNodeMatches(w, n) {
			names = append(names, n.Name)
		}
	}
	if len(names) == 0 {
		return fmt.Errorf("no node fits workspace steps; lower requests or use a larger node")
	}
	slices.Sort(names)
	// Authored PodSpecPatch is refused. This delivery patch is applied after Argo's
	// template/boundary/workflow affinity precedence, including shared templates.
	// The node set already intersects their required constraints.
	required := core.NodeSelector{NodeSelectorTerms: []core.NodeSelectorTerm{{MatchFields: []core.NodeSelectorRequirement{{Key: "metadata.name", Operator: core.NodeSelectorOpIn, Values: names}}}}}
	affinity := map[string]any{"nodeAffinity": map[string]any{"requiredDuringSchedulingIgnoredDuringExecution": required}}
	patch := map[string]json.RawMessage{}
	if w.Spec.PodSpecPatch != "" {
		if err := json.Unmarshal([]byte(w.Spec.PodSpecPatch), &patch); err != nil {
			return err
		}
	}
	raw, err := json.Marshal(affinity)
	if err != nil {
		return err
	}
	patch["affinity"] = raw
	raw, err = json.Marshal(patch)
	if err == nil {
		w.Spec.PodSpecPatch = string(raw)
	}
	return err
}

func (g *graph) workspaceRequests() core.ResourceList {
	largest := core.ResourceList{}
	for _, n := range g.nodes {
		if !g.inventory.reachable[n] {
			continue
		}
		pod := templateRequestPod(n)
		defaultPlacementRequests(pod)
		for name, request := range resources.PodRequests(pod, resources.PodResourcesOptions{}) {
			if request.Cmp(largest[name]) > 0 {
				largest[name] = request.DeepCopy()
			}
		}
	}
	return largest
}

func (g *graph) workspaceNodeMatches(w *wf.Workflow, n *core.Node) bool {
	specs := []core.PodSpec{{NodeSelector: w.Spec.NodeSelector, Affinity: w.Spec.Affinity}}
	for _, t := range g.nodes {
		if !g.inventory.reachable[t] {
			continue
		}
		specs = append(specs, core.PodSpec{NodeSelector: t.template.NodeSelector, Affinity: t.template.Affinity})
	}
	for _, spec := range specs {
		ok, err := nodeaffinity.GetRequiredNodeAffinity(&core.Pod{Spec: spec}).Match(n)
		if err != nil || !ok {
			return false
		}
	}
	return true
}

// The API defaults an omitted request from its limit.
func defaultPlacementRequests(pod *core.Pod) {
	for _, containers := range [][]core.Container{pod.Spec.Containers, pod.Spec.InitContainers} {
		for i := range containers {
			c := &containers[i]
			if c.Resources.Requests == nil {
				c.Resources.Requests = core.ResourceList{}
			}
			for name, limit := range c.Resources.Limits {
				if _, ok := c.Resources.Requests[name]; !ok {
					c.Resources.Requests[name] = limit.DeepCopy()
				}
			}
		}
	}
}

func (g *graph) workspaceStorage(w *wf.Workflow) bool {
	if len(w.Spec.VolumeClaimTemplates) > 0 {
		return true
	}
	volumes := slices.Clone(w.Spec.Volumes)
	for _, n := range g.nodes {
		if !g.inventory.reachable[n] {
			continue
		}
		volumes = append(volumes, n.template.Volumes...)
	}
	return slices.ContainsFunc(volumes, func(v core.Volume) bool { return v.PersistentVolumeClaim != nil })
}
