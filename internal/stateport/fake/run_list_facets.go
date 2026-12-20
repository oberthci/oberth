package fake

import (
	"context"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func (f *Runs) ReadRunList(ctx context.Context, q stateport.RunListFilter, held func(stateport.Run) bool) (stateport.RunListPage, error) {
	candidates, cursor, err := f.runListCandidates(ctx, q)
	if err != nil {
		return stateport.RunListPage{}, err
	}
	chosen, page := stateport.SelectRunList(q, candidates, cursor, held)
	bySequence := make(map[int64]stateport.RunListCandidate, len(candidates))
	for _, c := range candidates {
		bySequence[c.Sequence] = c
	}
	for _, seq := range chosen {
		c := bySequence[seq]
		v := c.Run
		v.Patched = c.Patched || v.Origin.Resumed()
		v.Assistance = stateport.Run{}.Assistance
		v.RunSummary = runSummary(v)
		v.DefaultBranchRef = v.DefaultBranch()
		v.Admission = adviceAdmission(v, false)
		v.Findings = nil
		page.Runs = append(page.Runs, v.Clone())
	}
	return page, nil
}

func (f *Runs) runListCandidates(ctx context.Context, q stateport.RunListFilter) ([]stateport.RunListCandidate, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "ReadRunList", false); err != nil {
		return nil, 0, err
	}
	if err := fakeRunFilter(q.RunFilter); err != nil {
		return nil, 0, err
	}
	if !stateport.ValidRunListView(q.View) {
		return nil, 0, runProblem(publicerr.InvalidInput)
	}
	cursorScope := q.RunFilter
	if q.SelectedRepos != nil {
		cursorScope.Repositories = q.SelectedRepos
	}
	cursor, err := f.data.cursor(cursorScope)
	if err != nil {
		return nil, 0, err
	}
	rows := f.data.selectedRuns(q.RunFilter)
	out := make([]stateport.RunListCandidate, 0, len(rows))
	for _, r := range rows {
		candidate := stateport.RunListCandidate{Run: r}
		for _, cycle := range r.Assistance.Cycles {
			if cycle.Patch.State == "sealed" || cycle.FixSHA != "" {
				candidate.PatchActors = append(candidate.PatchActors, cycle.Actor)
				candidate.Patched = candidate.Patched || cycle.FixSHA != "" || cycle.Outcome == "passed" || cycle.Outcome == "resumed"
			}
		}
		out = append(out, candidate)
	}
	return out, cursor, nil
}
