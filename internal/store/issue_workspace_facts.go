package store

import (
	"database/sql"
	"maps"

	"github.com/oberthci/oberth/internal/model"
)

// Priority toggles count each candidate under the other active list filters.
func (l issueList) priorityCounts(counts *model.IssueCounts) error {
	l.filter.Priority = ""
	var candidates model.IssueCounts
	for i := range l.facts {
		fact := &l.facts[i]
		listed, known := l.lists(fact, l.in)
		if !known {
			return refuse(corrupt, nil)
		}
		if listed && l.selects(fact) {
			// Selection already includes the requested open or closed view.
			candidates.CountPriority("", fact.priority, 1)
		}
	}
	counts.High, counts.Medium, counts.Low = candidates.High, candidates.Medium, candidates.Low
	return nil
}

func factMilestone(f issueFact) (int64, error) {
	var id sql.NullInt64
	if err := id.Scan(f.milestone); err != nil {
		return 0, databaseError(err)
	}
	return id.Int64, nil
}

func (l issueList) workspaceParents(scope issueScope, id int64) (map[int64]bool, error) {
	if id == 0 {
		return nil, nil
	}
	return l.scopeMilestoneParents(scope, []int64{id})
}

func (l issueList) scopeMilestoneParents(scope issueScope, ids []int64) (map[int64]bool, error) {
	selected := map[int64]bool{}
	for _, id := range ids {
		selected[id] = true
	}
	parents := maps.Clone(selected)
	for _, f := range l.facts {
		if f.kind != "milestone" {
			continue
		}
		parent, err := factMilestone(f)
		if err != nil {
			if !scope.in(&f) {
				continue
			}
			return nil, err
		}
		if parent > 0 && selected[parent] {
			parents[f.id] = true
		}
	}
	return parents, nil
}

func (l issueList) milestoneIDs(scope issueScope, id int64) ([]int64, error) {
	wanted := map[int64]bool{id: true}
	if id > 0 {
		for _, f := range l.facts {
			if f.id != id || !scope.in(&f) {
				continue
			}
			parent, err := factMilestone(f)
			if err != nil {
				return nil, err
			}
			wanted[parent] = true
		}
	}
	ids := []int64{}
	for _, f := range l.facts {
		if f.kind == "milestone" && scope.in(&f) && (id == 0 || wanted[f.id]) {
			ids = append(ids, f.id)
		}
	}
	return ids, nil
}

func (l issueList) workspaceGroup(f issueFact, scope issueScope, parents map[int64]bool) (int64, bool, error) {
	all := issueList{filter: l.filter.ForMilestoneCounts(), searchMatches: l.searchMatches}
	listed, known := all.lists(&f, scope.in)
	if !known {
		return 0, false, refuse(corrupt, nil)
	}
	if !listed {
		return 0, false, nil
	}
	parent, err := factMilestone(f)
	if err != nil {
		return 0, false, err
	}
	if parents != nil && !parents[parent] || l.filter.Working && l.views[f.id] != "working" {
		return 0, false, nil
	}
	return parent, true, nil
}
