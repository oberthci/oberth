package store

import (
	"context"
	"encoding/json"

	"time"

	"github.com/oberthci/oberth/internal/model"
)

// One grouped read supplies every milestone bar. The issue view restricts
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
	out := &model.IssueWorkspace{Milestones: milestones}
	if group := groups[0]; group.Counts != nil {
		out.Unassigned = *group.Counts
	}
	for _, c := range groups {
		out.Counts.Add(*c.Counts)
	}
	out.Counts.DeliveryIncomplete, out.Unassigned.DeliveryIncomplete = incomplete, incomplete
	l.fillMilestoneCounts(out, groups, incomplete)
	return out, nil
}

func (l issueList) fillMilestoneCounts(out *model.IssueWorkspace, groups map[int64]model.MilestoneProgress, incomplete bool) {
	for i := range out.Milestones {
		m := &out.Milestones[i]
		if l.filter.WorkspaceMilestone > 0 && m.ID != l.filter.WorkspaceMilestone {
			continue
		}
		group := groups[m.ID]
		c := model.IssueCounts{DeliveryIncomplete: incomplete}
		if group.Counts != nil {
			c.Add(*group.Counts)
		}
		m.ObserveClosedAt(group.LastClosedAt)
		for _, child := range out.Milestones {
			group := groups[child.ID]
			if child.Milestone != nil && *child.Milestone == m.ID && group.Counts != nil {
				c.Add(*group.Counts)
				m.ObserveClosedAt(group.LastClosedAt)
			}
		}
		if l.filter.WorkspaceMilestone > 0 {
			c = out.Counts
			for _, group := range groups {
				m.ObserveClosedAt(group.LastClosedAt)
			}
		}
		m.Counts = &c
	}
}

func (l issueList) workspaceGroups(ctx context.Context, scope issueScope, now time.Time) (map[int64]model.MilestoneProgress, error) {
	if err := ctx.Err(); err != nil {
		return nil, databaseError(err)
	}
	parents, err := l.workspaceParents(scope, l.filter.WorkspaceMilestone)
	if err != nil {
		return nil, err
	}
	groups := map[int64]model.MilestoneProgress{}
	for _, f := range l.facts {
		parent, listed, err := l.workspaceGroup(f, scope, parents)
		if err != nil {
			return nil, err
		}
		if !listed {
			continue
		}
		view := l.views[f.id]
		group := groups[parent]
		if group.Counts == nil {
			group.Counts = &model.IssueCounts{}
		}
		count := group.Counts
		count.CountIssue(view, f.observedStatus(), 1)
		count.CountPriority(view, f.priority, 1)
		if lock, ok := l.work[f.id]; ok && view == "working" && lock.Live(now) {
			count.AddAgent(lock.Session().Key())
		}
		at, err := f.closingTime()
		if err != nil {
			return nil, err
		}
		group.ObserveClosedAt(at)
		groups[parent] = group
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

func (f issueFact) closingTime() (*time.Time, error) {
	if f.state != "closed" || f.closedAt == "" {
		return nil, nil
	}
	at, err := time.Parse(time.RFC3339Nano, f.closedAt)
	if err != nil {
		return nil, refuse(corrupt, err)
	}
	return &at, nil
}
