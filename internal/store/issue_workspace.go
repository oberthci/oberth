package store

import (
	"context"
	"encoding/json"

	"time"

	"github.com/oberthci/oberth/internal/model"
)

// One grouped read supplies every open milestone bar. The issue view restricts
// the grouped read to its milestone; its parent supplies the display prefix.
func (l issueList) workspace(ctx context.Context, scope issueScope, now time.Time, incomplete bool) (*model.IssueWorkspace, error) {
	groups, err := l.workspaceGroups(ctx, scope, now)
	if err != nil {
		return nil, err
	}
	milestones, err := l.milestones(ctx, scope, l.filter.WorkspaceMilestone)
	if err != nil {
		return nil, err
	}
	out := &model.IssueWorkspace{Milestones: milestones, Unassigned: groups[0]}
	for _, c := range groups {
		out.Counts.Add(c)
	}
	out.Counts.DeliveryIncomplete, out.Unassigned.DeliveryIncomplete = incomplete, incomplete
	l.fillMilestoneCounts(out, groups, incomplete)
	return out, nil
}

func (l issueList) fillMilestoneCounts(out *model.IssueWorkspace, groups map[int64]model.IssueCounts, incomplete bool) {
	for i := range out.Milestones {
		m := &out.Milestones[i]
		if m.State == model.IssueClosed || l.filter.WorkspaceMilestone > 0 && m.ID != l.filter.WorkspaceMilestone {
			continue
		}
		c := groups[m.ID]
		c.DeliveryIncomplete = incomplete
		for _, child := range out.Milestones {
			if child.Milestone != nil && *child.Milestone == m.ID {
				c.Add(groups[child.ID])
			}
		}
		if l.filter.WorkspaceMilestone > 0 {
			c = out.Counts
		}
		m.Counts = &c
	}
}

func (l issueList) workspaceGroups(ctx context.Context, scope issueScope, now time.Time) (map[int64]model.IssueCounts, error) {
	if err := ctx.Err(); err != nil {
		return nil, databaseError(err)
	}
	parents, err := l.workspaceParents(scope, l.filter.WorkspaceMilestone)
	if err != nil {
		return nil, err
	}
	groups := map[int64]model.IssueCounts{}
	for _, f := range l.facts {
		parent, listed, err := l.workspaceGroup(f, scope, parents)
		if err != nil {
			return nil, err
		}
		if !listed {
			continue
		}
		view := l.views[f.id]
		count := groups[parent]
		count.CountIssue(view, f.observedStatus(), 1)
		count.CountPriority(view, f.priority, 1)
		if lock, ok := l.work[f.id]; ok && view == "working" && lock.Live(now) {
			count.AddAgent(lock.Session().Key())
		}
		groups[parent] = count
	}
	return groups, nil
}

func (l issueList) milestones(ctx context.Context, scope issueScope, id int64) ([]model.MilestoneProgress, error) {
	ids, err := l.milestoneIDs(scope, id)
	if err != nil {
		return nil, err
	}
	query := `SELECT value FROM issues WHERE id IN (SELECT value FROM json_each(?))`
	args := []any{encode(ids)}
	rows, err := l.tx.QueryContext(ctx, query+` ORDER BY id DESC`, args...)
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	out := []model.MilestoneProgress{}
	for rows.Next() {
		var body string
		var v model.MilestoneProgress
		if err = rows.Scan(&body); err != nil {
			return nil, databaseError(err)
		}
		if err = json.Unmarshal([]byte(body), &v.Issue); err != nil {
			return nil, refuse(corrupt, err)
		}
		if err := l.readRowLease(ctx, &v.Issue); err != nil {
			return nil, err
		}
		v.View = l.views[v.ID]
		v.Body, v.History = "", nil
		out = append(out, v)
	}
	return out, databaseError(rows.Err())
}
