package store

import (
	"context"
	"database/sql"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

// The same descendant set bounds list counts and the atomic close check.
const milestoneChildren = `EXISTS(SELECT 1 FROM issue_milestones m WHERE m.issue_id=issues.id AND
 (m.milestone_id=? OR m.milestone_id IN (SELECT issue_id FROM issue_milestones WHERE milestone_id=?)))`

func requireMilestoneAccess(ctx context.Context, tx *sql.Tx, a stateport.Action, ids []int64) error {
	for _, id := range ids {
		parent, err := readIssue(ctx, tx, id)
		if err != nil {
			return err
		}
		if !a.AllowsIssueUpstream(parent.Upstream) {
			return refuse(missing, nil)
		}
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
	for _, id := range issue.Milestones {
		parent, err := readIssue(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := issue.ValidateMilestoneLink(parent, hasMilestones); err != nil {
			return err
		}
	}
	return nil
}

func checkMilestoneChildren(ctx context.Context, tx *sql.Tx, issue model.Issue) (bool, error) {
	if issue.Kind != model.IssueMilestone || issue.ID == 0 {
		return false, nil
	}
	var hasMilestones, foreign bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM issue_milestones m JOIN issues i ON i.id=m.issue_id WHERE m.milestone_id=? AND json_extract(i.value,'$.kind')='milestone')`, issue.ID).Scan(&hasMilestones)
	if err != nil {
		return false, databaseError(err)
	}
	if issue.Upstream != "" && issue.Upstream != "global" {
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM issue_milestones m JOIN issues i ON i.id=m.issue_id WHERE m.milestone_id=? AND i.upstream<>?)`, issue.ID, issue.Upstream).Scan(&foreign)
		if err != nil {
			return false, databaseError(err)
		}
	}
	if foreign {
		return false, publicerr.New(publicerr.InvalidInput, "milestone scope mismatch", "Choose the same upstream or global.", nil)
	}
	return hasMilestones, nil
}

func checkMilestoneDelete(ctx context.Context, tx *sql.Tx, issue model.Issue) error {
	if issue.Kind != model.IssueMilestone {
		return nil
	}
	var linked bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM issue_milestones WHERE milestone_id=?)`, issue.ID).Scan(&linked)
	if err != nil {
		return databaseError(err)
	}
	if linked {
		return publicerr.New(publicerr.Conflict, "milestone has issues", "Move or unlink its issues first.", nil)
	}
	return nil
}
