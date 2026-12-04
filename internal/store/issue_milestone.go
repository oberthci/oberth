package store

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

// The same descendant set bounds list counts and the atomic close check.
const milestoneChildren = `(milestone=? OR milestone IN (SELECT id FROM issues WHERE milestone=? AND json_extract(value,'$.kind')='milestone'))`

func requireMilestoneAccess(ctx context.Context, tx *sql.Tx, a stateport.Action, id *int64) error {
	if id == nil || *id == 0 {
		return nil
	}
	parent, err := readIssue(ctx, tx, *id)
	if err != nil {
		return err
	}
	if !a.AllowsIssueUpstream(parent.Upstream) {
		return refuse(missing, nil)
	}
	return nil
}

// Read the graph in the writer's transaction, including children when a
// milestone moves. No caller-supplied snapshot can authorize a stale link.
func checkIssueMilestone(ctx context.Context, tx *sql.Tx, issue model.Issue) error {
	children, err := milestoneMembers(ctx, tx, issue.ID)
	if err != nil {
		return err
	}
	hasMilestones := false
	for _, child := range children {
		hasMilestones = hasMilestones || child.Kind == model.IssueMilestone
		if err := child.ValidateMilestoneLink(issue, false); err != nil {
			return err
		}
	}
	if issue.Milestone == nil {
		return nil
	}
	parent, err := readIssue(ctx, tx, *issue.Milestone)
	if err != nil {
		return err
	}
	return issue.ValidateMilestoneLink(parent, hasMilestones)
}

func milestoneMembers(ctx context.Context, tx *sql.Tx, id int64) ([]model.Issue, error) {
	rows, err := tx.QueryContext(ctx, `SELECT value FROM issues WHERE milestone=?`, id)
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	var children []model.Issue
	for rows.Next() {
		var body string
		var child model.Issue
		if err := rows.Scan(&body); err != nil {
			return nil, databaseError(err)
		}
		if err := json.Unmarshal([]byte(body), &child); err != nil {
			return nil, refuse(corrupt, err)
		}
		children = append(children, child)
	}
	return children, databaseError(rows.Err())
}

func checkMilestoneClose(ctx context.Context, tx *sql.Tx, issue model.Issue) error {
	if issue.Kind != model.IssueMilestone {
		return nil
	}
	var open bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM issues WHERE state='open' AND `+milestoneChildren+`)`, issue.ID, issue.ID).Scan(&open)
	if err != nil {
		return databaseError(err)
	}
	if open {
		return publicerr.New(publicerr.Conflict, "milestone has open issues", "Close or move the open issues first.", nil)
	}
	return nil
}

func checkMilestoneDelete(ctx context.Context, tx *sql.Tx, issue model.Issue) error {
	var linked bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM issues WHERE milestone=?)`, issue.ID).Scan(&linked)
	if err != nil {
		return databaseError(err)
	}
	if linked {
		return publicerr.New(publicerr.Conflict, "milestone has issues", "Move or unlink its issues first.", nil)
	}
	return nil
}
