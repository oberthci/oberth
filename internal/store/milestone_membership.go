package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

const milestoneMembershipSchema = `
CREATE TABLE issue_milestones(
 issue_id INTEGER NOT NULL REFERENCES issues(id) ON DELETE CASCADE,
 milestone_id INTEGER NOT NULL REFERENCES issues(id),
 PRIMARY KEY(issue_id,milestone_id),
 CHECK(issue_id>0 AND milestone_id>0 AND issue_id<>milestone_id)
);
CREATE INDEX milestone_members ON issue_milestones(milestone_id,issue_id);
`

func migrateMilestoneMembership(ctx context.Context, tx *sql.Tx) error {
	var issue int64
	var link string
	err := tx.QueryRowContext(ctx, `SELECT i.id,json_quote(json_extract(i.value,'$.milestone'))
 FROM issues i LEFT JOIN issues m ON m.id=json_extract(i.value,'$.milestone')
 WHERE json_valid(i.value) AND json_extract(i.value,'$.milestone') IS NOT NULL
 AND (m.id IS NULL OR m.id=i.id OR m.id<=0)
 ORDER BY i.id LIMIT 1`).Scan(&issue, &link)
	if err == nil {
		remedy := fmt.Sprintf("Open the database with the previous release, clear or correct the milestone of issue #%d, then upgrade.", issue)
		problem := publicerr.New(publicerr.InvalidInput, fmt.Sprintf("Issue #%d: bad link.", issue), remedy, nil)
		problem.Detail = "Milestone link: " + link
		return problem
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	if _, err := tx.ExecContext(ctx, milestoneMembershipSchema); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO issue_milestones(issue_id,milestone_id)
 SELECT id,json_extract(value,'$.milestone') FROM issues
 WHERE json_valid(value) AND json_extract(value,'$.milestone') IS NOT NULL;
 UPDATE issues SET value=json_remove(value,'$.milestone') WHERE json_valid(value) AND json_type(value,'$.milestone') IS NOT NULL;`)
	return err
}

// The index supplies stable membership order in the issue's existing read statement.
const issueMembershipJSON = `(SELECT json_group_array(milestone_id) FROM
 (SELECT milestone_id FROM issue_milestones WHERE issue_id=i.id ORDER BY milestone_id))`

func decodeMemberships(raw string, issue *model.Issue) error {
	if err := json.Unmarshal([]byte(raw), &issue.Milestones); err != nil {
		return undecodable(issueRecord, err)
	}
	if len(issue.Milestones) == 0 {
		issue.Milestones = nil
	}
	return nil
}

func saveMemberships(ctx context.Context, tx *sql.Tx, issue model.Issue) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM issue_milestones WHERE issue_id=?`, issue.ID); err != nil {
		return databaseError(err)
	}
	for _, id := range issue.Milestones {
		if _, err := tx.ExecContext(ctx, `INSERT INTO issue_milestones(issue_id,milestone_id) VALUES(?,?)`, issue.ID, id); err != nil {
			return databaseError(err)
		}
	}
	return nil
}

func encodeStoredIssue(issue model.Issue) string {
	return encode(struct {
		model.Issue
		Milestones []int64 `json:"milestones,omitempty"`
	}{Issue: issue})
}
