package store

import (
	"context"
	"database/sql"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

// The same descendant set bounds list counts and the atomic close check.
const milestoneChildren = `(json_extract(value,'$.milestone')=? OR json_extract(value,'$.milestone') IN (SELECT id FROM issues WHERE json_extract(value,'$.milestone')=? AND json_extract(value,'$.kind')='milestone'))`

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
	hasMilestones, err := checkMilestoneChildren(ctx, tx, issue)
	if err != nil {
		return err
	}
	return checkMilestoneLink(ctx, tx, issue, hasMilestones)
}

func checkMilestoneLink(ctx context.Context, tx *sql.Tx, issue model.Issue, hasMilestones bool) error {
	if issue.Milestone == nil {
		return nil
	}
	parent, err := readIssue(ctx, tx, *issue.Milestone)
	if err != nil {
		return err
	}
	return issue.ValidateMilestoneLink(parent, hasMilestones)
}

func checkMilestoneChildren(ctx context.Context, tx *sql.Tx, issue model.Issue) (bool, error) {
	if issue.Kind != model.IssueMilestone || issue.ID == 0 {
		return false, nil
	}
	var hasMilestones, foreign bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM issues WHERE json_extract(value,'$.milestone')=? AND json_extract(value,'$.kind')='milestone')`, issue.ID).Scan(&hasMilestones)
	if err != nil {
		return false, databaseError(err)
	}
	if issue.Upstream != "" && issue.Upstream != "global" {
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM issues WHERE json_extract(value,'$.milestone')=? AND upstream<>?)`, issue.ID, issue.Upstream).Scan(&foreign)
		if err != nil {
			return false, databaseError(err)
		}
	}
	if foreign {
		return false, publicerr.New(publicerr.InvalidInput, "milestone scope mismatch", "Choose the same upstream or global.", nil)
	}
	return hasMilestones, nil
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
	if issue.Kind != model.IssueMilestone {
		return nil
	}
	var linked bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM issues WHERE json_extract(value,'$.milestone')=?)`, issue.ID).Scan(&linked)
	if err != nil {
		return databaseError(err)
	}
	if linked {
		return publicerr.New(publicerr.Conflict, "milestone has issues", "Move or unlink its issues first.", nil)
	}
	return nil
}
