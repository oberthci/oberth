package fake

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"

	"github.com/oberthci/oberth/internal/model"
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
				candidate.PatchActors = append(candidate.PatchActors, f.data.patchingActor(cycle))
				candidate.Patched = true
			}
		}
		out = append(out, candidate)
	}
	slices.SortFunc(out, func(a, b stateport.RunListCandidate) int { return cmp.Compare(b.Sequence, a.Sequence) })
	return out, cursor, nil
}

func (m *runMemory) patchingActor(c model.AssistCycle) string {
	for i := len(m.audits) - 1; i >= 0; i-- {
		row := m.audits[i]
		var audit stateport.HoldAudit
		if row.ResourceID != c.RunID || row.Action != "run.assist" ||
			json.Unmarshal([]byte(row.Details), &audit) != nil || audit.Cycle == nil {
			continue
		}
		if recordedCyclePatch(audit, c) {
			return row.Actor
		}
	}
	return c.Actor
}

func recordedCyclePatch(audit stateport.HoldAudit, c model.AssistCycle) bool {
	if audit.NodeID != c.NodeID || audit.PodUID != c.PodUID || audit.Cycle.NativeUID != c.NativeUID || audit.Cycle.Generation != c.Generation {
		return false
	}
	p := audit.Cycle.Patch
	return c.Patch.State == "sealed" && p != nil && p.Digest == c.Patch.Digest || c.FixSHA != "" && audit.Cycle.FixSHA == c.FixSHA
}
