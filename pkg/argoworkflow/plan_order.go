package argoworkflow

import (
	"cmp"
	"slices"
)

// executionOrder places DAG tasks by dependency level, retaining declaration
// order within each level. Steps calls retain their declared group order.
// Invalid cycles retain the remaining declaration order for inspection.
func executionOrder(calls []*call) []*call {
	tasks := map[string]bool{}
	for _, c := range calls {
		if c.dag {
			tasks[c.name] = true
		}
	}
	if len(tasks) == 0 {
		return calls
	}
	placed := map[string]bool{}
	rest, ordered := slices.Clone(calls), make([]*call, 0, len(calls))
	for len(rest) > 0 {
		ready, blocked := []*call{}, []*call{}
		for _, c := range rest {
			if slices.ContainsFunc(c.after, func(name string) bool { return tasks[name] && !placed[name] && name != c.name }) {
				blocked = append(blocked, c)
			} else {
				ready = append(ready, c)
			}
		}
		if len(ready) == 0 {
			return append(ordered, rest...)
		}
		for _, c := range ready {
			placed[c.name] = true
		}
		ordered = append(ordered, ready...)
		rest = blocked
	}
	return ordered
}

// anchor is the original entry index plus one; zero denotes ordinary work.
type planPosition struct {
	parallel bool
	level    int
	declared []int
	serial   bool
	anchor   int
}

// compare orders by start level, then by declaration: the walk follows
// dependencies, so its own order does not keep declared ties.
func (x planPosition) compare(y planPosition) int {
	return cmp.Or(cmp.Compare(x.level, y.level), slices.Compare(x.declared, y.declared))
}

// lastPosition attaches a hook to the last leaf of its invocation after sorting.
func (p *planner) lastPosition(start int) int {
	last := -1
	for i := start; i < len(p.plan.Entries); i++ {
		if p.positions[i].anchor == 0 && (last < 0 || p.positions[i].compare(p.positions[last]) >= 0) {
			last = i
		}
	}
	return last + 1
}

// Workflow exit runs after the entrypoint and expression-triggered lifecycle hooks.
func workflowOrder(calls []*call) []*call {
	ordered := slices.Clone(calls)
	slices.SortStableFunc(ordered, func(a, b *call) int {
		if (a.suffix == "onExit") == (b.suffix == "onExit") {
			return 0
		}
		if a.suffix == "onExit" {
			return 1
		}
		return -1
	})
	return ordered
}

// Exit hooks are a completion barrier; expression hooks can begin with their owner.
// Both keep their owner's display anchor instead of joining ordinary level groups.
func (p *planner) invokeHook(c *call, parent string, level int, end *int) bool {
	p.level = level
	if c.suffix == "onExit" {
		p.level = *end
	}
	if !p.invoke(c, parent) {
		return false
	}
	*end = max(*end, p.end)
	return true
}
