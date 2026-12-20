package store

import (
	"context"
	"database/sql"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

const runIssueSchema = `
CREATE TABLE run_issue_mentions(
  run_id TEXT PRIMARY KEY NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
  issue_ids TEXT NOT NULL CHECK(json_valid(issue_ids) AND json_type(issue_ids)='array'),
  more INTEGER NOT NULL CHECK(more IN (0,1))
) STRICT;
`

type runIssueMentions struct {
	ids  []int64
	more bool
}

func saveRunIssues(ctx context.Context, tx *sql.Tx, runID string, mentions runIssueMentions) error {
	if len(mentions.ids) == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO run_issue_mentions(run_id,issue_ids,more) VALUES(?,?,?)`, runID, encode(mentions.ids), mentions.more)
	return databaseError(err)
}

func copyRunIssues(ctx context.Context, tx *sql.Tx, runID, sourceID string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO run_issue_mentions(run_id,issue_ids,more)
 SELECT ?,issue_ids,more FROM run_issue_mentions WHERE run_id=?`, runID, sourceID)
	return databaseError(err)
}

// Match by primary key so unrelated repositories and issue bodies are not
// visited. Cap the result after repository filtering and deduplication.
func mentionedIssues(ctx context.Context, tx *sql.Tx, repo string, ids []int64) ([]int64, bool, error) {
	if len(ids) == 0 {
		return nil, false, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT i.id FROM json_each(?) j CROSS JOIN issues i ON i.id=j.value
 WHERE i.repo=? ORDER BY i.id LIMIT ?`, encode(ids), repo, model.MaxCommitIssues+1)
	if err != nil {
		return nil, false, databaseError(err)
	}
	found, err := promotionIssueCandidates(rows)
	if len(found) > model.MaxCommitIssues {
		return found[:model.MaxCommitIssues], true, err
	}
	return found, false, err
}

func rerunIssueSource(ctx context.Context, tx *sql.Tx, input stateport.Acceptance) (string, error) {
	if input.RerunOf == "" {
		return "", nil
	}
	source, err := loadRun(ctx, tx, input.RerunOf)
	if err != nil {
		return "", err
	}
	r := input.Request
	if source.Repo != r.Repo || source.Ref != r.Ref {
		return "", refuse(conflict, nil)
	}
	if len(r.CommitIssueIDs) == 0 && r.CommitSHA != nil && source.CommitSHA != nil && *r.CommitSHA == *source.CommitSHA {
		return source.ID, nil
	}
	return "", nil
}

func recordRunIssues(ctx context.Context, tx *sql.Tx, runID string, r model.CIRequest) error {
	ids, more, err := mentionedIssues(ctx, tx, r.Repo, r.CommitIssueIDs)
	if err != nil {
		return err
	}
	return saveRunIssues(ctx, tx, runID, runIssueMentions{ids: ids, more: more})
}
