package argoworkflow

import (
	"cmp"
	"slices"

	"github.com/oberthci/oberth/internal/admissioncontract"
)

// Entries with the same global start level share a group across nested templates.
// Serial calls and attached hooks never share a parallel border.
func (p *planner) orderEntries() {
	indices := make([]int, len(p.plan.Entries))
	attached := map[int][]int{}
	for i := range indices {
		indices[i] = i
		p.plan.Entries[i].ParallelGroup = 0
		if anchor := p.positions[i].anchor; anchor > 0 {
			attached[anchor-1] = append(attached[anchor-1], i)
		}
	}
	slices.SortStableFunc(indices, func(a, b int) int { return cmp.Compare(p.positions[a].level, p.positions[b].level) })
	p.groupLevels(indices)
	entries := make([]admissioncontract.PlanEntry, 0, len(indices))
	for _, i := range indices {
		if p.positions[i].anchor > 0 {
			continue
		}
		entries = append(entries, p.plan.Entries[i])
		// Every descendant of a hook inherits its ordinary owner's anchor.
		for _, hook := range attached[i] {
			entries = append(entries, p.plan.Entries[hook])
		}
	}
	p.plan.Entries = entries
}

func (p *planner) groupLevels(indices []int) {
	p.nextGroup = 0
	for start := 0; start < len(indices); {
		end := start + 1
		for end < len(indices) && p.positions[indices[end]].level == p.positions[indices[start]].level {
			end++
		}
		p.groupLevel(indices[start:end])
		start = end
	}
}

func (p *planner) groupLevel(indices []int) {
	count, group := 0, 0
	for _, i := range indices {
		if p.canGroup(i) {
			count++
		}
	}
	for _, i := range indices {
		entry := &p.plan.Entries[i]
		if !p.canGroup(i) || count < 2 && !entry.FanOut {
			continue
		}
		if group == 0 {
			p.nextGroup++
			group = p.nextGroup
		}
		entry.ParallelGroup = group
	}
}

func parallelLeaf(c *call) bool {
	return c.target != nil && leaf(c.target.template)
}

func (p *planner) collapsedCall(c *call, path string) bool {
	entry := p.dynamicEntry(path, c.name, c.target)
	entry.FanOut = parallelLeaf(c) && (c.dynamic || len(c.items) > 0)
	return p.append(entry, parallelLeaf(c))
}

func (p *planner) canGroup(index int) bool {
	pos := p.positions[index]
	return pos.parallel && pos.anchor == 0 && !pos.serial
}
