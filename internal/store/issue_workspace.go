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
	f := model.IssueFilter{Windows: l.filter.Windows, Milestone: l.filter.WorkspaceMilestone}
	set, args := issueDeliverySet(scope, f, now, l.delivery)
	set, args = l.workSet(set, args, now)
	if l.filter.Working {
		set = `SELECT * FROM (` + set + `) WHERE working`
	}
	// Sort scalar observations, rather than carrying authored bodies into the
	// grouping sorter and evaluating their JSON expressions again afterwards.
	query := `WITH observed AS MATERIALIZED (SELECT coalesce(json_extract(value,'$.milestone'),0) milestone,state,work_status,stale,working,lease_agent,issue_view FROM (` + set + `))
 SELECT milestone,state,work_status,issue_view,count(*),sum(stale),sum(working),json_group_array(DISTINCT CASE WHEN working THEN lease_agent END) FROM observed GROUP BY 1,2,3,4`
	rows, err := l.tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	groups := map[int64]model.IssueCounts{}
	for rows.Next() {
		var id int64
		var state, view string
		var status any
		var n, stale, working int
		var agents string
		if err = rows.Scan(&id, &state, &status, &view, &n, &stale, &working, &agents); err != nil {
			return nil, databaseError(err)
		}
		c := groups[id]
		if l.views != nil {
			if c.Views == nil {
				c.Views = map[string]int{}
			}
			c.Views[view] += n
		}
		value, _ := status.(string)
		c.Add(issueGroupCounts(state, value, n, stale))
		c.Working += working
		var keys []*string
		if err := json.Unmarshal([]byte(agents), &keys); err != nil {
			return nil, refuse(corrupt, err)
		}
		for _, key := range keys {
			if key != nil {
				c.AddAgent(*key)
			}
		}
		groups[id] = c
	}
	return groups, databaseError(rows.Err())
}

func issueGroupCounts(state, status string, n, stale int) model.IssueCounts {
	c := model.IssueCounts{Stale: stale}
	if state == "closed" {
		c.Closed = n
		return c
	}
	c.Open = n
	switch status {
	case "todo":
		c.Todo = n
	case "active":
		c.Active = n
		c.StaleActive = stale
	case "waiting":
		c.Waiting = n
	case "review":
		c.Review = n
	case "landed":
		c.Landed = n
	case "released":
		c.Released = n
	}
	return c
}

func (l issueList) milestones(ctx context.Context, scope issueScope, id int64) ([]model.MilestoneProgress, error) {
	query := `SELECT value FROM issues WHERE ` + scope.sql + ` AND json_extract(value,'$.kind')='milestone'`
	args := append([]any{}, scope.args...)
	if id > 0 {
		query += ` AND (id=? OR id=(SELECT json_extract(value,'$.milestone') FROM issues WHERE id=?))`
		args = append(args, id, id)
	}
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
		if err = readIssueLease(ctx, l.tx, &v.Issue); err != nil {
			return nil, err
		}
		v.Body, v.History = "", nil
		out = append(out, v)
	}
	return out, databaseError(rows.Err())
}
