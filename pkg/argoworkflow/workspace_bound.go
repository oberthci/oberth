package argoworkflow

import (
	"fmt"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/admissioncontract"
	core "k8s.io/api/core/v1"
)

// Only reachable mounted named claims can already pin the run. Claim templates
// are created for this run; unused declarations and shadowed volumes do not pin it.
func (g *graph) workspaceBoundVolumes(hooks admissioncontract.PrepareHooks, nodes []*core.Node) ([]core.PodSpec, []admissioncontract.Finding, error) {
	if hooks.BoundVolume == nil {
		return nil, nil, nil
	}
	var specs []core.PodSpec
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
		specs = append(specs, spec)
	}
	return specs, findings, nil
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
