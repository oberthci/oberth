package argoworkflow

import (
	"fmt"
	"slices"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	core "k8s.io/api/core/v1"
)

// workspaceBinding is the node affinity of one mounted named claim's bound PV.
type workspaceBinding struct {
	claim string
	spec  core.PodSpec
}

func workspaceBindingSpecs(bound []workspaceBinding) []core.PodSpec {
	specs := make([]core.PodSpec, 0, len(bound))
	for _, b := range bound {
		specs = append(specs, b.spec)
	}
	return specs
}

// Only reachable mounted named claims can already pin the run. Claim templates
// are created for this run; unused declarations and shadowed volumes do not pin it.
func (g *graph) workspaceBoundVolumes(hooks admissioncontract.PrepareHooks, nodes []*core.Node) ([]workspaceBinding, []admissioncontract.Finding, error) {
	if hooks.BoundVolume == nil {
		return nil, nil, nil
	}
	var bound []workspaceBinding
	var findings []admissioncontract.Finding
	for _, name := range g.workspaceBoundClaims() {
		pv, err := hooks.BoundVolume(g.ctx, name)
		if err != nil {
			return nil, nil, err
		}
		if pv == nil || pv.Spec.NodeAffinity == nil || pv.Spec.NodeAffinity.Required == nil {
			continue
		}
		spec := core.PodSpec{Affinity: &core.Affinity{NodeAffinity: &core.NodeAffinity{RequiredDuringSchedulingIgnoredDuringExecution: pv.Spec.NodeAffinity.Required}}}
		var matched []string
		for _, n := range nodes {
			if _, ok := workspaceNodeTerm([]core.PodSpec{spec}, n); ok {
				matched = append(matched, n.Name)
			}
		}
		slices.Sort(matched)
		where := strings.Join(matched, ", ")
		if where == "" {
			where = "no matching nodes"
		}
		path := fmt.Sprintf("spec (claim %s, volume %s, nodes: %s)", name, pv.Name, where)
		findings = append(findings, finding(path, "workspace_volumes"))
		bound = append(bound, workspaceBinding{claim: name, spec: spec})
	}
	return bound, findings, nil
}

func (g *graph) workspaceBoundClaims() []string {
	claims := map[string]bool{}
	for _, n := range g.nodes {
		if !g.inventory.reachable[n] {
			continue
		}
		for v := range g.holdSharedMounts(n.template) {
			if !v.perRun {
				claims[v.name] = true
			}
		}
	}
	return sortedKeys(claims)
}

// Only known node bindings link steps; unpinned claims may use network storage.
// The run-wide placement still holds every step to nodes that fit the largest.
// Each linked group must have a fitting node holding all its bound claims.
func (g *graph) workspaceBoundImpossible(w *wf.Workflow, nodes []*core.Node, bound []workspaceBinding) bool {
	groups := map[holdSharedVolume][]core.PodSpec{}
	pinned := map[holdSharedVolume]bool{}
	for _, b := range bound {
		pinned[holdSharedVolume{name: b.claim}] = true
	}
	root := g.workspaceVolumeRoots(pinned)
	for _, b := range bound {
		r := root(holdSharedVolume{name: b.claim})
		groups[r] = append(groups[r], b.spec)
	}
	for _, specs := range groups {
		if len(g.workspaceCandidates(w, nodes, specs...)) == 0 {
			return true
		}
	}
	return false
}

// Link only known node-bound claims that reachable steps mount together.
func (g *graph) workspaceVolumeRoots(pinned map[holdSharedVolume]bool) func(holdSharedVolume) holdSharedVolume {
	parent := map[holdSharedVolume]holdSharedVolume{}
	root := func(v holdSharedVolume) holdSharedVolume {
		for {
			p, ok := parent[v]
			if !ok || p == v {
				return v
			}
			v = p
		}
	}
	for _, n := range g.nodes {
		if !g.inventory.reachable[n] {
			continue
		}
		var first *holdSharedVolume
		for v := range g.holdSharedMounts(n.template) {
			if !pinned[v] {
				continue
			}
			if first == nil {
				first = &v
				continue
			}
			if a, b := root(v), root(*first); a != b {
				parent[a] = b
			}
		}
	}
	return root
}
