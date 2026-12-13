package argoworkflow

import "slices"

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
	level  int
	serial bool
	anchor int
}

// lastPosition attaches a hook to the last leaf of its invocation after sorting.
func (p *planner) lastPosition(start int) int {
	last := -1
	for i := start; i < len(p.plan.Entries); i++ {
		if p.positions[i].anchor == 0 && (last < 0 || p.positions[i].level >= p.positions[last].level) {
			last = i
		}
	}
	return last + 1
}
