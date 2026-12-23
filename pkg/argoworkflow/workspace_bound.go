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

// Each step needs a fitting node that holds all the bound claims it mounts.
// Claims without a node binding pin nothing, and steps may use different nodes,
// so a bound volume reachable from several nodes does not join their steps.
// The run-wide placement still holds every step to nodes that fit the largest.
func (g *graph) workspaceBoundImpossible(w *wf.Workflow, nodes []*core.Node, bound []workspaceBinding) bool {
	specs := map[holdSharedVolume]core.PodSpec{}
	for _, b := range bound {
		specs[holdSharedVolume{name: b.claim}] = b.spec
	}
	for _, n := range g.nodes {
		if !g.inventory.reachable[n] {
			continue
		}
		var mounted []core.PodSpec
		for v := range g.holdSharedMounts(n.template) {
			if spec, ok := specs[v]; ok {
				mounted = append(mounted, spec)
			}
		}
		if len(mounted) > 0 && len(g.workspaceCandidates(w, nodes, mounted...)) == 0 {
			return true
		}
	}
	return false
}
