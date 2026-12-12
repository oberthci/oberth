package argoworkflow

import wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"

type artifactInvocation struct {
	parent    *node
	arguments wf.Arguments
}

type inputLocationInventory struct {
	incoming map[*node][]artifactInvocation
	memo     map[slot][]*wf.ArtifactLocation
}

// Collect the locations native ProcessArgs can supply at every admitted call.
// A supplied artifact replaces even a declaration with its own location.
func (g *graph) holdInputLocations() map[string]map[string][]*wf.ArtifactLocation {
	inventory := inputLocationInventory{incoming: g.holdInputInvocations(), memo: map[slot][]*wf.ArtifactLocation{}}
	result := map[string]map[string][]*wf.ArtifactLocation{}
	for _, n := range g.nodes {
		if !leaf(n.template) {
			continue
		}
		inputs := map[string][]*wf.ArtifactLocation{}
		for _, a := range n.template.Inputs.Artifacts {
			inputs[a.Name] = inventory.locations(slot{n, a.Name})
		}
		result[n.key] = inputs
	}
	return result
}

func (g *graph) holdInputInvocations() map[*node][]artifactInvocation {
	incoming := map[*node][]artifactInvocation{}
	for _, c := range g.roots {
		if c.target == nil || c.inspectionOnly {
			continue
		}
		args := c.arguments
		if c.path == "spec.entrypoint" {
			args = g.workflow.Spec.Arguments
		}
		incoming[c.target] = append(incoming[c.target], artifactInvocation{nil, args})
	}
	for _, n := range g.nodes {
		if !g.inventory.reachable[n] {
			continue
		}
		for _, c := range edges(n) {
			if c.target == nil || c.inspectionOnly {
				continue
			}
			incoming[c.target] = append(incoming[c.target], artifactInvocation{n, c.arguments})
		}
	}
	return incoming
}

func (inventory *inputLocationInventory) locations(s slot) []*wf.ArtifactLocation {
	if values, ok := inventory.memo[s]; ok {
		return values
	}
	inventory.memo[s] = []*wf.ArtifactLocation{nil}
	declared := s.node.template.Inputs.Artifacts.GetArtifactByName(s.name)
	if declared == nil {
		return inventory.memo[s]
	}
	calls := inventory.incoming[s.node]
	if len(calls) == 0 {
		calls = []artifactInvocation{{}}
	}
	values := []*wf.ArtifactLocation{}
	seen := map[*wf.ArtifactLocation]bool{}
	for _, invocation := range calls {
		for _, location := range inventory.argumentLocations(invocation, declared) {
			if !seen[location] {
				seen[location] = true
				values = append(values, location)
			}
		}
	}
	inventory.memo[s] = values
	return values
}

// Ordinary parent-input forwarding retains a location known at admission.
// Runtime outputs and expressions stay unknown; this is not an evaluator.
func (inventory *inputLocationInventory) argumentLocations(invocation artifactInvocation, declared *wf.Artifact) []*wf.ArtifactLocation {
	arg := invocation.arguments.GetArtifactByName(declared.Name)
	if arg == nil {
		return []*wf.ArtifactLocation{&declared.ArtifactLocation}
	}
	if arg.FromExpression != "" {
		return []*wf.ArtifactLocation{nil}
	}
	if arg.From == "" {
		return []*wf.ArtifactLocation{&arg.ArtifactLocation}
	}
	if name := inputReference(arg.From); invocation.parent != nil && name != "" {
		return inventory.locations(slot{invocation.parent, name})
	}
	return []*wf.ArtifactLocation{nil}
}
