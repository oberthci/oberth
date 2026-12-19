package store

import (
	"cmp"
	"github.com/oberthci/oberth/internal/model"
	"maps"
	"slices"
)

// Priority toggles count each candidate under the other active list filters.
func (l issueList) priorityCounts(counts *model.IssueCounts) error {
	l.filter.Priority = ""
	var candidates model.IssueCounts
	for i := range l.facts {
		fact := &l.facts[i]
		listed, known := l.lists(fact, l.in)
		if !known {
			return undecodable(issueRecord, nil)
		}
		if listed && l.selects(fact) {
			// Selection already includes the requested open or closed view.
			candidates.CountPriority("", fact.priority, 1)
		}
	}
	counts.High, counts.Medium, counts.Low = candidates.High, candidates.Medium, candidates.Low
	return nil
}

func (l issueList) workspaceParents(id int64) map[int64]bool {
	if id == 0 {
		return nil
	}
	return l.scopeMilestoneParents([]int64{id})
}

func (l issueList) scopeMilestoneParents(ids []int64) map[int64]bool {
	selected := map[int64]bool{}
	for _, id := range ids {
		selected[id] = true
	}
	parents := maps.Clone(selected)
	for _, f := range l.facts {
		if f.kind != "milestone" {
			continue
		}
		for _, parent := range f.milestones {
			if selected[parent] {
				parents[f.id] = true
			}
		}
	}
	return parents
}

func (l issueList) milestoneIDs(scope issueScope, id int64) []int64 {
	wanted := map[int64]bool{id: true}
	if id > 0 {
		for _, f := range l.facts {
			if f.id != id || !scope.in(&f) {
				continue
			}
			for _, parent := range f.milestones {
				wanted[parent] = true
			}
		}
	}
	ids := []int64{}
	for _, f := range l.facts {
		if f.kind == "milestone" && scope.in(&f) && (id == 0 || wanted[f.id]) {
			ids = append(ids, f.id)
		}
	}
	return ids
}

func (l issueList) workspaceLists(f issueFact, scope issueScope, parents map[int64]bool) (bool, error) {
	all := issueList{filter: l.filter.ForMilestoneCounts(), searchMatches: l.searchMatches}
	listed, known := all.lists(&f, scope.in)
	if !known {
		return false, undecodable(issueRecord, nil)
	}
	if !listed {
		return false, nil
	}
	if parents != nil && !factInMilestones(f, parents) || l.filter.Working && l.views[f.id] != "working" {
		return false, nil
	}
	return true, nil
}

func factInMilestones(f issueFact, ids map[int64]bool) bool {
	if len(f.milestones) == 0 {
		return ids[0]
	}
	for _, id := range f.milestones {
		if ids[id] {
			return true
		}
	}
	return false
}

func (l issueList) rowMemberships(v *model.Issue) {
	i, ok := slices.BinarySearchFunc(l.facts, v.ID, func(f issueFact, id int64) int { return cmp.Compare(f.id, id) })
	if ok {
		v.Milestones = slices.Clone(l.facts[i].milestones)
	}
}
