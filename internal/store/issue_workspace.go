package store

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"

	"time"

	"github.com/oberthci/oberth/internal/model"
)

// One grouped read supplies every milestone bar. The issue view restricts
// the grouped read to its milestone; its parent supplies the display prefix.
func (l issueList) workspace(ctx context.Context, scope issueScope, now time.Time, facets map[int64]model.IssueMilestoneCount) (*model.IssueWorkspace, error) {
	groups, err := l.workspaceGroups(ctx, scope, now)
	if err != nil {
		return nil, err
	}
	milestones, err := l.milestones(ctx, scope, l.filter.WorkspaceMilestone)
	if err != nil {
		return nil, err
	}
	out := &model.IssueWorkspace{Milestones: milestones}
	if l.filter.MatchingMilestones {
		out.Milestones = slices.DeleteFunc(out.Milestones, func(m model.MilestoneProgress) bool {
			if facets[m.ID].Count > 0 {
				return false
			}
			if l.filter.MatchesMilestone(m) {
				out.Omitted++
			}
			return true
		})
	}
	if group := groups[0]; group.Counts != nil {
		out.Unassigned = *group.Counts
	}
	if total := groups[-1]; total.Counts != nil {
		out.Counts = *total.Counts
	}
	l.fillMilestoneCounts(out, groups)
	out.PageMilestones(l.filter)
	if err := l.readMilestonePage(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (l issueList) fillMilestoneCounts(out *model.IssueWorkspace, groups map[int64]model.MilestoneProgress) {
	for i := range out.Milestones {
		m := &out.Milestones[i]
		if l.filter.WorkspaceMilestone > 0 && m.ID != l.filter.WorkspaceMilestone {
			continue
		}
		group := groups[m.ID]
		c := model.IssueCounts{}
		if group.Counts != nil {
			c.Add(*group.Counts)
		}
		m.Counts = &c
		m.ObserveClosedAt(group.LastClosedAt)
	}
}

func (l issueList) workspaceGroups(ctx context.Context, scope issueScope, now time.Time) (map[int64]model.MilestoneProgress, error) {
	if err := ctx.Err(); err != nil {
		return nil, databaseError(err)
	}
	parents := l.workspaceParents(l.filter.WorkspaceMilestone)
	groups := map[int64]model.MilestoneProgress{}
	for _, f := range l.facts {
		listed, err := l.workspaceLists(f, scope, parents)
		if err != nil {
			return nil, err
		}
		if !listed {
			continue
		}
		for id := range l.membershipScopes(f) {
			group := groups[id]
			if err := l.countWorkspaceFact(&group, f, now); err != nil {
				return nil, err
			}
			groups[id] = group
		}
	}
	return groups, nil
}

func (l issueList) countWorkspaceFact(group *model.MilestoneProgress, f issueFact, now time.Time) error {
	if group.Counts == nil {
		group.Counts = &model.IssueCounts{}
	}
	view := l.views[f.id]
	group.Counts.CountIssue(view, 1)
	group.Counts.CountPriority(view, f.priority, 1)
	if lock, ok := l.work[f.id]; ok && view == model.IssueViewInProgress && lock.Live(now) {
		group.Counts.AddAgent(lock.Session().AgentKey())
	}
	at, err := f.closingTime()
	group.ObserveClosedAt(at)
	return err
}

func (l issueList) milestones(ctx context.Context, scope issueScope, id int64) ([]model.MilestoneProgress, error) {
	ids := l.milestoneIDs(scope, id)
	query := `SELECT id,json_extract(value,'$.title'),coalesce(json_extract(value,'$.short_title'),''),coalesce(json_extract(value,'$.due'),''),json_extract(value,'$.state') FROM issues WHERE id IN (SELECT value FROM json_each(?))`
	rows, err := l.tx.QueryContext(ctx, query, encode(ids))
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	out := []model.MilestoneProgress{}
	for rows.Next() {
		var v model.MilestoneProgress
		if err := rows.Scan(&v.ID, recordField[string]{issueRecord, &v.Title}, &v.ShortTitle, &v.Due, recordField[model.IssueState]{issueRecord, &v.State}); err != nil {
			return nil, databaseError(err)
		}
		l.rowMemberships(&v.Issue)
		out = append(out, v)
	}
	return out, databaseError(rows.Err())
}

// Decode full metadata only for the chosen page. Bodies/history never leave SQLite.
func (l issueList) readMilestonePage(ctx context.Context, w *model.IssueWorkspace) error {
	ids := []int64{}
	positions := map[int64]int{}
	for i, v := range w.Milestones {
		ids = append(ids, v.ID)
		positions[v.ID] = i
	}
	rows, err := l.tx.QueryContext(ctx, `SELECT json_remove(value,'$.body','$.history') FROM issues WHERE id IN (SELECT value FROM json_each(?))`, encode(ids))
	if err != nil {
		return databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var raw string
		var v model.Issue
		if err := rows.Scan(&raw); err != nil {
			return databaseError(err)
		}
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return undecodable(issueRecord, err)
		}
		row := &w.Milestones[positions[v.ID]]
		v.Milestones = row.Milestones
		if err := l.readRowLease(ctx, &v); err != nil {
			return err
		}
		v.View = l.views[v.ID]
		row.Issue = v
	}
	return databaseError(rows.Err())
}

func (f issueFact) closingTime() (*time.Time, error) {
	if f.state != "closed" || f.closedAt == "" {
		return nil, nil
	}
	at, err := time.Parse(time.RFC3339Nano, f.closedAt)
	if err != nil {
		return nil, undecodable(issueRecord, err)
	}
	return &at, nil
}

func (l issueList) membershipScopes(f issueFact) map[int64]bool {
	ids := map[int64]bool{-1: true}
	if len(f.milestones) == 0 {
		ids[0] = true
	}
	for _, id := range f.milestones {
		ids[id] = true
		i, ok := slices.BinarySearchFunc(l.facts, id, func(f issueFact, id int64) int { return cmp.Compare(f.id, id) })
		if ok && l.facts[i].kind == "milestone" {
			for _, parent := range l.facts[i].milestones {
				ids[parent] = true
			}
		}
	}

	return ids
}

// milestoneFacets counts matching rows and unfiltered progress in the same scope.
func (l issueList) milestoneFacets(facts []issueFact) (map[int64]model.IssueMilestoneCount, model.IssueSuggestions, error) {
	facets := map[int64]model.IssueMilestoneCount{0: {}}
	for i := range facts {
		f := &facts[i]
		if f.kind == string(model.IssueMilestone) && l.in(f) {
			facets[f.id] = model.IssueMilestoneCount{}
		}
	}
	matching := l
	l.filter = l.filter.ForMilestoneCounts()
	if !matching.filter.MatchingMilestones {
		matching.filter = l.filter
	}
	suggestions := model.NewIssueSuggestionSet()
	for i := range facts {
		f := &facts[i]
		if !l.in(f) || f.kind == string(model.IssueMilestone) {
			continue
		}
		agent := ""
		if worker, ok := l.locks[f.id]; ok {
			agent = model.IssueWorkerLabel(&worker)
		}
		suggestions.Add(l.views[f.id], f.repo, f.labels, agent, model.IssueRunLabel(l.running[f.id].actor))
		listed, known := l.lists(f, l.in)
		if !known {
			return nil, model.IssueSuggestions{}, undecodable(issueRecord, nil)
		}
		matched, err := matching.milestoneMatch(f, listed)
		if err != nil {
			return nil, model.IssueSuggestions{}, err
		}
		countMilestoneFacets(facets, l.membershipScopes(*f), f.state == string(model.IssueClosed), matched)
	}
	return facets, suggestions.Values(), nil
}

func (l issueList) milestoneMatch(f *issueFact, listed bool) (bool, error) {
	if !listed || !l.matchesSelection(f) {
		return false, nil
	}
	matched, known := l.matchesMembership(f)
	if !known {
		return false, undecodable(issueRecord, nil)
	}
	return matched, nil
}

func countMilestoneFacets(facets map[int64]model.IssueMilestoneCount, scopes map[int64]bool, closed, matched bool) {
	for id := range scopes {
		facet, visible := facets[id]
		if !visible {
			continue
		}
		facet.Total++
		if closed {
			facet.Done++
		}
		if matched {
			facet.Count++
		}
		facets[id] = facet
	}
}
