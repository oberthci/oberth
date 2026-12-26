package argoworkflow

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/admissioncontract"
	core "k8s.io/api/core/v1"
	resources "k8s.io/component-helpers/resource"
)

func (g *graph) workspaceCapacityFindings(nodes []*core.Node) []admissioncontract.Finding {
	var findings []admissioncontract.Finding
	aliases := g.workspaceStepAliases()
	for _, n := range g.nodes {
		if !g.inventory.reachable[n] {
			continue
		}
		pod := templateRequestPod(n)
		defaultPlacementRequests(pod)
		requests := resources.PodRequests(pod, resources.PodResourcesOptions{})
		for _, node := range nodes {
			for _, name := range slices.Sorted(maps.Keys(requests)) {
				request, free := requests[name], node.Status.Allocatable[name]
				if request.Cmp(free) > 0 {
					path := fmt.Sprintf("%s%s (%s: %s %s > %s allocatable)", n.path, aliases[n], node.Name, name, request.String(), free.String())
					findings = append(findings, finding(path, "workspace_capacity"))
				}
			}
		}
	}

	slices.SortFunc(findings, func(a, b admissioncontract.Finding) int { return strings.Compare(a.Path, b.Path) })
	return findings
}

func (g *graph) workspaceCapacityRefusal(nodes []*core.Node) error {
	findings := g.workspaceCapacityFindings(nodes)
	if len(findings) == 0 {
		findings = append(findings, finding("spec", "workspace_capacity"))
	}
	return &AdmissionError{Findings: findings}
}

func (g *graph) workspaceBoundShortfalls(nodes []*core.Node, specs []core.PodSpec, explained map[string]bool) string {
	var pinned []*core.Node
	for _, node := range nodes {
		if explained[node.Name] {
			continue
		}
		if _, ok := workspaceNodeTerm(specs, node); ok {
			explained[node.Name] = true
			pinned = append(pinned, node)
		}
	}
	if len(pinned) == 0 {
		return ""
	}
	var detail strings.Builder
	for _, f := range g.workspaceCapacityFindings(pinned) {
		detail.WriteString(" (")
		detail.WriteString(f.Path)
		detail.WriteByte(')')
	}
	return detail.String()
}
