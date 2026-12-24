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
	claim   string
	spec    core.PodSpec
	finding admissioncontract.Finding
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
func (g *graph) workspaceBoundVolumes(hooks admissioncontract.PrepareHooks, nodes []*core.Node) ([]workspaceBinding, error) {
	if hooks.BoundVolume == nil {
		return nil, nil
	}
	var bound []workspaceBinding
	for _, name := range g.workspaceBoundClaims() {
		pv, err := hooks.BoundVolume(g.ctx, name)
		if err != nil {
			return nil, err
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
		path := fmt.Sprintf(" (claim %s, volume %s, nodes: %s)", name, pv.Name, where)
		bound = append(bound, workspaceBinding{claim: name, spec: spec, finding: finding(path, "workspace_volumes")})
	}
	return bound, nil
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

// A template can serve several steps. Name a reachable use without repeating
// the same set of binding findings for every invocation.
func (g *graph) workspaceStepAliases() map[*node]string {
	calls := slices.Clone(g.roots)
	for _, n := range g.nodes {
		if g.inventory.reachable[n] {
			calls = append(calls, edges(n)...)
		}
	}
	aliases := map[*node]string{}
	for _, c := range calls {
		if !workspacePodCall(c) || c.inline != nil || c.name == "" || c.name == c.target.template.Name {
			continue
		}
		if aliases[c.target] == "" {
			aliases[c.target] = fmt.Sprintf(" (step %q)", c.name)
		}
	}
	return aliases
}

// Each step needs a fitting node that holds all the bound claims it mounts.
// Claims without a node binding pin nothing, and steps may use different nodes,
// so a bound volume reachable from several nodes does not join their steps.
// The run-wide placement still holds every step to nodes that fit the largest.
func (g *graph) workspaceBoundImpossible(w *wf.Workflow, nodes []*core.Node, bound []workspaceBinding) []admissioncontract.Finding {
	var findings []admissioncontract.Finding
	var aliases map[*node]string
	for _, n := range g.nodes {
		if !g.inventory.reachable[n] {
			continue
		}
		mounts := g.holdSharedMounts(n.template)
		var mounted []workspaceBinding
		for _, b := range bound {
			if _, ok := mounts[holdSharedVolume{name: b.claim}]; ok {
				mounted = append(mounted, b)
			}
		}
		if len(mounted) > 0 && len(g.workspaceCandidates(w, nodes, workspaceBindingSpecs(mounted)...)) == 0 {
			if aliases == nil {
				aliases = g.workspaceStepAliases()
			}
			for _, b := range mounted {
				f := b.finding
				f.Path = n.path + aliases[n] + f.Path
				f.Path += g.workspaceBoundShortfalls(nodes, mounted)
				findings = append(findings, f)
			}
		}
	}
	return findings
}
