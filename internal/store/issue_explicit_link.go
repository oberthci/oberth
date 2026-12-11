package store

import (
	"context"
	"database/sql"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// Only an explicit code link accepts a release older than the issue. Imports
// and release-time closure retain their creation/reopen floor.
func (s *Store) closeExplicitlyLinkedIssue(ctx context.Context, tx *sql.Tx, issue *model.Issue, action stateport.Action) error {
	if issue.State != model.IssueOpen || issue.Kind != model.IssueManual || issue.Repo == "" || issue.Branch == "" {
		return nil
	}
	if err := ensureReceivedIndex(ctx, tx); err != nil {
		return err
	}
	var head string
	err := tx.QueryRowContext(ctx, `SELECT coalesce((SELECT object_sha FROM temp.receive_heads
 WHERE repo_id=(SELECT id FROM repositories WHERE canonical=?) AND ref=?),'')`, issue.Repo, issue.Branch).Scan(&head)
	if err != nil {
		return databaseError(err)
	}
	if head == "" || !action.MatchesIssueHead(*issue, head) {
		return nil
	}
	evidence := evidenceState{}
	if err := evidence.load(ctx, tx, nil, []string{issue.Repo}); err != nil {
		return err
	}
	promotions, publications := evidence.records()
	tag, found := model.IssueReleaseTag(promotions, publications, *issue, head)
	if !found {
		return nil
	}
	issue.ReleasedIn = tag
	if err := s.closeReleasedIssue(ctx, tx, *issue, "system"); err != nil {
		return err
	}
	*issue, err = readIssue(ctx, tx, issue.ID)
	return err
}
