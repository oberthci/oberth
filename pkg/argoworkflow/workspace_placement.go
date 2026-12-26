package argoworkflow

import (
	"encoding/json"
	"slices"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/publicerr"
	core "k8s.io/api/core/v1"
	resources "k8s.io/component-helpers/resource"
	"k8s.io/component-helpers/scheduling/corev1/nodeaffinity"
)

// Restrict workspace consumers to nodes whose allocatable meets every step's
// requests. Kubernetes accounts for occupied resources and chooses the node.
func (g *graph) workspacePlacement(w *wf.Workflow, hooks admissioncontract.PrepareHooks) error {
	if !g.workspaceStorage(w) {
		return nil
	}
	var nodes []*core.Node
	if hooks.PlacementNodes != nil {
		nodes = hooks.PlacementNodes()
	}
	var requirements workspaceRequirements
	var terms []core.NodeSelectorTerm
	if len(nodes) > 0 {
		requirements = workspaceRequirements{requests: g.workspaceRequests(), constraints: g.workspaceConstraints(w)}
		terms = requirements.candidates(nodes)
		if len(terms) == 0 {
			return g.workspaceCapacityRefusal(nodes)
		}
	}
	bound, err := g.workspaceBoundVolumes(hooks, nodes)
	if err != nil {
		return err
	}
	if len(nodes) == 0 {
		if len(bound) > 0 {
			return publicerr.New(publicerr.Unavailable, "workspace node inventory unavailable", "Try again when node observations are available.", nil)
		}
		return nil // Missing evidence cannot establish that no node fits.
	}
	if len(bound) > 0 {
		if pinned := requirements.candidates(nodes, workspaceBindingSpecs(bound)...); len(pinned) > 0 {
			terms = pinned
		} else if findings := g.workspaceBoundImpossible(requirements, nodes, bound); len(findings) > 0 {
			return &AdmissionError{Findings: findings}
		}
		// Otherwise each step has a fitting node for its own bound claims. Kubernetes
		// pins each Pod by its own volumes within the size-only placement.
	}

	return applyWorkspacePlacement(w, terms)
}

func applyWorkspacePlacement(w *wf.Workflow, terms []core.NodeSelectorTerm) error {
	slices.SortFunc(terms, func(a, b core.NodeSelectorTerm) int {
		return strings.Compare(a.MatchFields[0].Values[0], b.MatchFields[0].Values[0])
	})
	// Authored PodSpecPatch is refused. This delivery patch is applied after Argo's
	// template/boundary/workflow affinity precedence, including shared templates.
	// The node set already intersects their required constraints.
	required := core.NodeSelector{NodeSelectorTerms: terms}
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

// Only the mounted volumes vary between steps. Collect the run-wide requests
// and constraints once, including when many steps share a pinned cache.
type workspaceRequirements struct {
	requests    core.ResourceList
	constraints []core.PodSpec
}

func (r workspaceRequirements) candidates(nodes []*core.Node, volumes ...core.PodSpec) []core.NodeSelectorTerm {
	specs := append(r.constraints, volumes...)
	terms := []core.NodeSelectorTerm{}
	for _, n := range nodes {
		fits := true
		for name, request := range r.requests {
			if request.Cmp(n.Status.Allocatable[name]) > 0 {
				fits = false
			}
		}
		if term, ok := workspaceNodeTerm(specs, n); fits && ok {
			terms = append(terms, term)
		}
	}
	return terms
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

// Argo chooses nodeSelector and affinity independently, first on the Pod
// template, then its boundary, then the Workflow. Only effective settings
// restrict placement. Repeated calls need each predicate just once.
func (g *graph) workspaceConstraints(w *wf.Workflow) []core.PodSpec {
	defaults := &wf.Template{NodeSelector: w.Spec.NodeSelector, Affinity: w.Spec.Affinity}
	var specs []core.PodSpec
	selectors, affinities := map[*wf.Template]bool{}, map[*wf.Template]bool{}
	add := func(calls []*call, boundary *wf.Template) {
		for _, c := range calls {
			if !workspacePodCall(c) {
				continue
			}
			selector, affinity := workspacePredicates(c.target.template, boundary, defaults)
			if len(selector.NodeSelector) > 0 && !selectors[selector] {
				specs = append(specs, core.PodSpec{NodeSelector: selector.NodeSelector})
				selectors[selector] = true
			}
			if affinity.Affinity != nil && !affinities[affinity] {
				specs = append(specs, core.PodSpec{Affinity: affinity.Affinity})
				affinities[affinity] = true
			}
		}
	}
	add(g.roots, defaults)
	for _, n := range g.nodes {
		if g.inventory.reachable[n] {
			add(edges(n), n.template)
		}
	}
	return specs
}

func workspacePodCall(c *call) bool {
	return !c.inspectionOnly && c.target != nil && leaf(c.target.template) && c.target.template.Suspend == nil
}

func workspacePredicates(t, boundary, defaults *wf.Template) (selector, affinity *wf.Template) {
	selector, affinity = defaults, defaults
	for _, candidate := range []*wf.Template{boundary, t} {
		if len(candidate.NodeSelector) > 0 {
			selector = candidate
		}
		if candidate.Affinity != nil {
			affinity = candidate
		}
	}
	return selector, affinity
}

func workspaceNodeTerm(specs []core.PodSpec, n *core.Node) (core.NodeSelectorTerm, bool) {
	term := core.NodeSelectorTerm{MatchFields: []core.NodeSelectorRequirement{{Key: "metadata.name", Operator: core.NodeSelectorOpIn, Values: []string{n.Name}}}}
	for _, spec := range specs {
		ok, err := nodeaffinity.GetRequiredNodeAffinity(&core.Pod{Spec: spec}).Match(n)
		if err != nil || !ok {
			return term, false
		}
		// Retain a satisfied branch from each authored OR selector. Node names alone
		// would discard the authored predicate if labels changed before a later Pod.
		branch := workspaceAffinityBranch(spec.Affinity, n)
		term.MatchExpressions = append(term.MatchExpressions, branch.MatchExpressions...)
		term.MatchFields = append(term.MatchFields, branch.MatchFields...)
	}
	return term, true
}

func workspaceAffinityBranch(affinity *core.Affinity, n *core.Node) core.NodeSelectorTerm {
	if affinity == nil || affinity.NodeAffinity == nil || affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution == nil {
		return core.NodeSelectorTerm{}
	}
	for _, term := range affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms {
		selector, err := nodeaffinity.NewNodeSelector(&core.NodeSelector{NodeSelectorTerms: []core.NodeSelectorTerm{term}})
		if err == nil && selector.Match(n) {
			return term
		}
	}
	return core.NodeSelectorTerm{}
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
