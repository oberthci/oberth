package argojob

import (
	"slices"

	"github.com/oberthci/oberth/internal/stepmodel"
)

// The registry mutex protects rows and their reverse Node links. Counts retain
// a link until the last retained step using that Node has been replaced.
func (t *timingOwner) setRow(path string, value stepmodel.NativeTiming) {
	r := t.owner.timings
	if r.owners[t.binding.Workflow.Name] != t {
		t.steps[path] = value
		return
	}
	previous, next := timingNodes(t.steps[path]), timingNodes(value)
	for _, name := range previous {
		if !slices.Contains(next, name) {
			t.nodes[name]--
			if t.nodes[name] == 0 {
				delete(t.nodes, name)
				r.removeNodeLink(name, t)
			}
		}
	}
	for _, name := range next {
		if slices.Contains(previous, name) {
			continue
		}
		if t.nodes == nil {
			t.nodes = map[string]int{}
		}
		t.nodes[name]++
		if r.nodes[name] == nil {
			r.nodes[name] = map[*timingOwner]struct{}{}
		}
		r.nodes[name][t] = struct{}{}
	}
	t.steps[path] = value
}

func timingNodes(value stepmodel.NativeTiming) []string {
	var names []string
	for _, a := range value.Attempts {
		if a.Evicted && a.AssignedNode != "" && a.ControllerFinished != nil && !slices.Contains(names, a.AssignedNode) {
			names = append(names, a.AssignedNode)
		}
	}
	return names
}

func (r *timingRegistry) removeNodeLink(name string, owner *timingOwner) {
	delete(r.nodes[name], owner)
	if len(r.nodes[name]) == 0 {
		delete(r.nodes, name)
	}
}

func (r *timingRegistry) removeNodeOwner(owner *timingOwner) {
	for name := range owner.nodes {
		r.removeNodeLink(name, owner)
	}
	owner.nodes = nil
}
