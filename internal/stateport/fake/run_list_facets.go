package fake

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func (f *Runs) ReadRunList(ctx context.Context, q stateport.RunListFilter, holdSince *time.Time, held func(stateport.Run) bool) (stateport.RunListPage, error) {
	candidates, rows, cursor, err := f.runListCandidates(ctx, q)
	if err != nil {
		return stateport.RunListPage{}, err
	}
	textMatches := map[int64]bool{}
	bySequence := make(map[int64]int, len(candidates))
	for i, row := range candidates {
		bySequence[row.Sequence] = i
		if q.NeedsText(row) && q.MatchesProjectedText(row, rows[i].RunSummary) {
			textMatches[row.Sequence] = true
		}
	}
	chosen, page := q.SelectRunList(candidates, cursor, textMatches, stateport.RunListHoldObserver(holdSince, held))
	for _, seq := range chosen {
		i := bySequence[seq]
		v := rows[i]
		v.Patched = candidates[i].Patched || v.Origin.Resumed()
		v.Assistance = stateport.Run{}.Assistance
		v.RunSummary = runSummary(v)
		v.DefaultBranchRef = v.DefaultBranch()
		v.Admission = adviceAdmission(v, false)
		v.Findings = nil
		page.Runs = append(page.Runs, v.Clone())
	}
	return page, nil
}

func (f *Runs) runListCandidates(ctx context.Context, q stateport.RunListFilter) ([]stateport.RunListCandidate, []stateport.Run, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "ReadRunList", false); err != nil {
		return nil, nil, 0, err
	}
	if err := fakeRunFilter(q.RunFilter); err != nil {
		return nil, nil, 0, err
	}
	if !stateport.ValidRunListView(q.View) {
		return nil, nil, 0, runProblem(publicerr.InvalidInput)
	}
	cursorScope := q.RunFilter
	if q.SelectedRepos != nil {
		cursorScope.Repositories = q.SelectedRepos
	}
	cursor, err := f.data.cursor(cursorScope)
	if err != nil {
		return nil, nil, 0, err
	}
	rows := f.data.selectedRuns(q.RunFilter)
	slices.SortFunc(rows, func(a, b stateport.Run) int { return cmp.Compare(b.Sequence, a.Sequence) })
	out := make([]stateport.RunListCandidate, 0, len(rows))
	for _, r := range rows {
		meta := stateport.RunListMetadata{ScheduleSkipped: r.ScheduleSkipped, ID: r.ID, Repo: r.Repo, Ref: r.Ref, Status: r.Status, FinishedAt: r.FinishedAt}
		if r.CommitSHA != nil {
			meta.CommitSHA = *r.CommitSHA
		}
		origin := stateport.RunListOrigin{Actor: r.Origin.Actor, AssistRequested: r.Origin.AssistRequested,
			WorkflowName: r.Origin.WorkflowName, WorkflowUID: r.Origin.NativeUID(), ResumedFrom: r.Origin.ResumedFrom, ResumeUID: r.Origin.ResumeUID}
		candidate := stateport.RunListCandidate{Sequence: r.Sequence, Revision: r.Revision, RunListMetadata: meta, RunListOrigin: origin}
		for _, cycle := range r.Assistance.Cycles {
			if cycle.Patch.State == "sealed" || cycle.FixSHA != "" {
				candidate.PatchActors = append(candidate.PatchActors, f.data.patchingActor(cycle))
				candidate.Patched = true
			}
		}
		out = append(out, candidate)
	}
	return out, rows, cursor, nil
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
