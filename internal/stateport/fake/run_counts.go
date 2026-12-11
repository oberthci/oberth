package fake

import (
	"context"

	"cmp"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"slices"
)

func (f *Runs) RunCounts(ctx context.Context, scope []string) (map[stepmodel.RunStatus]int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "RunCounts", false); err != nil {
		return nil, err
	}
	counts := map[stepmodel.RunStatus]int{}
	for _, r := range f.data.runs {
		if visibleRun(scope, r.Repo) {
			counts[r.Status]++
		}
	}
	return counts, nil
}

func (f *Runs) RunCountGroups(ctx context.Context, q stateport.RunFilter) ([]stateport.RunCountGroup, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "RunCountGroups", false); err != nil {
		return nil, err
	}
	counts := map[string]map[stepmodel.RunStatus]int{}
	var current map[string]bool
	if q.CurrentRefs {
		current = f.data.currentRefIDs()
	}
	for _, r := range f.data.runs {
		if !countedRun(r, q) || q.CurrentRefs && !current[r.ID] {
			continue
		}
		if counts[r.Repo] == nil {
			counts[r.Repo] = map[stepmodel.RunStatus]int{}
		}
		counts[r.Repo][r.Status]++
	}
	out := []stateport.RunCountGroup{}
	for repo, statuses := range counts {
		for status, n := range statuses {
			out = append(out, stateport.RunCountGroup{Repo: repo, Status: status, Count: n})
		}
	}
	slices.SortFunc(out, func(a, b stateport.RunCountGroup) int {
		if n := cmp.Compare(a.Repo, b.Repo); n != 0 {
			return n
		}
		return cmp.Compare(a.Status, b.Status)
	})
	return out, nil
}

func countedRun(r stateport.Run, q stateport.RunFilter) bool {
	return (q.AfterSequence == 0 || r.Sequence > q.AfterSequence) && selectedRun(r, q)
}
