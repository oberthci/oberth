package store

import (
	"context"
	"database/sql"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// A delivered receipt or passed promotion can complete release evidence, in
// either arrival order. Record delivery before committing that evidence.
func (s *Store) closeReleasedIssues(ctx context.Context, tx *sql.Tx, m mutation) error {
	var query string
	switch m.resource {
	case "publication":
		query = `SELECT r.canonical FROM publications p JOIN repositories r ON r.id=p.repo_id WHERE p.id=? AND p.status='delivered' AND EXISTS (SELECT 1 FROM publications d INDEXED BY released_tag WHERE d.repo_id=p.repo_id AND d.status='delivered' AND json_extract(d.value,'$.release') IS NOT NULL)`
	case "promotion":
		query = `SELECT r.canonical FROM promotions p JOIN repositories r ON r.id=p.repo_id WHERE p.id=? AND p.status='passed' AND EXISTS (SELECT 1 FROM publications d INDEXED BY released_tag WHERE d.repo_id=p.repo_id AND d.status='delivered' AND json_extract(d.value,'$.release') IS NOT NULL)`
	default:
		return nil
	}
	var repo string
	if err := tx.QueryRowContext(ctx, query, m.id).Scan(&repo); err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return databaseError(err)
	}
	_, err := s.closeRepoReleasedIssues(ctx, tx, repo, m.actor)
	return err
}

func (s *Store) closeRepoReleasedIssues(ctx context.Context, tx *sql.Tx, repo, actor string) (int, error) {
	ids, err := releasedIssueIDs(ctx, tx, repo)
	if err != nil {
		return 0, err
	}
	for i, fix := range ids {
		issue, err := readIssue(ctx, tx, fix.id)
		if err != nil {
			return i, err
		}
		if err = s.closeReleasedIssue(ctx, tx, issue, issueRelease{actor, fix.sha}); err != nil {
			return i, err
		}
	}
	return len(ids), nil
}

// Guard the extractions with one validation of the saved issue.
const releasedIssueCandidate = `CASE WHEN json_valid(value) THEN json_extract(value,'$.kind')='manual' AND coalesce(json_extract(value,'$.branch'),'')!='' AND json_extract(value,'$.awaiting_verification') IS NULL END`

const releasedIssueIDsQuery = `SELECT id FROM issues WHERE repo=? AND state='open' AND ` + releasedIssueCandidate

type releasedFix struct {
	id  int64
	sha string
}

func releasedIssueIDs(ctx context.Context, tx *sql.Tx, repo string) ([]releasedFix, error) {
	rows, err := tx.QueryContext(ctx, releasedIssueIDsQuery, repo)
	if err != nil {
		return nil, databaseError(err)
	}
	ids := []int64{}
	err = deliveryRows(rows, nil, func(rows *sql.Rows) error {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
		return nil
	})
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	facts, err := readIssueFacts(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	evidence := evidenceState{}
	if err = evidence.load(ctx, tx, nil, []string{repo}); err != nil {
		return nil, err
	}
	dates := deliveryDates(evidence.promotions, evidence.receipts)

	out := []releasedFix{}
	for _, fact := range facts {
		date := dates[repo][fact.branch]
		if fact.floor.Valid && date.after(fact.floor.Float64, false) == "released" {
			out = append(out, releasedFix{fact.id, date.releasedSHA})
		}
	}
	return out, nil
}

type issueRelease struct{ actor, sha string }

func (s *Store) closeReleasedIssue(ctx context.Context, tx *sql.Tx, issue model.Issue, release issueRelease) error {
	fix := model.IssueVerification{SHA: release.sha}
	if issue.VerifyLive {
		err := tx.QueryRowContext(ctx, `SELECT json_extract(origin,'$.actor') FROM runs INDEXED BY run_commit
 WHERE repo_id=(SELECT id FROM repositories WHERE canonical=?) AND json_extract(summary,'$.commit_sha')=? AND ref=?
 AND json_extract(origin,'$.trigger')='branch' AND coalesce(json_extract(origin,'$.rerun_of'),'')=''
 ORDER BY sequence LIMIT 1`, issue.Repo, release.sha, issue.Branch).Scan(&fix.Pusher)
		if err != nil && err != sql.ErrNoRows {
			return databaseError(err)
		}
	}
	events := stateport.ReleaseIssue(&issue, fix, release.actor, s.options.Clock().UTC())
	if err := s.saveIssue(ctx, tx, &issue, false); err != nil {
		return err
	}
	return s.writeEvents(ctx, tx, events)
}

// Issues lead: no index reads issues by repository, so a repository-first
// plan would walk the issues once per repository.
const releasedIssueReposQuery = `SELECT DISTINCT i.repo FROM issues i CROSS JOIN repositories r ON r.canonical=i.repo WHERE i.state='open' AND ` + releasedIssueCandidate + ` AND EXISTS (SELECT 1 FROM publications p WHERE p.repo_id=r.id AND p.status='delivered' AND json_extract(p.value,'$.release') IS NOT NULL)`

// Apply the same delivery transition when opening an existing store.
// A repository without newly covered open issues writes nothing.
func (s *Store) reconcileReleasedIssues(ctx context.Context) error {
	rows, err := s.readers.QueryContext(ctx, releasedIssueReposQuery)
	if err != nil {
		return databaseError(err)
	}
	repos := []string{}
	err = deliveryRows(rows, nil, func(rows *sql.Rows) error {
		var repo string
		if err := rows.Scan(&repo); err != nil {
			return err
		}
		repos = append(repos, repo)
		return nil
	})
	if err != nil {
		return err
	}
	for _, repo := range repos {
		needed, err := s.releasedRepoNeedsClose(ctx, repo)
		if err != nil {
			return err
		}
		if !needed {
			continue
		}
		m := mutation{"system", "issue.release", "repository", repo, nil}
		err = s.change(ctx, m, func(tx *sql.Tx) error {
			n, err := s.closeRepoReleasedIssues(ctx, tx, repo, "system")
			if err == nil && n == 0 {
				return unchanged{}
			}
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) releasedRepoNeedsClose(ctx context.Context, repo string) (bool, error) {
	tx, err := s.readers.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return false, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	ids, err := releasedIssueIDs(ctx, tx, repo)
	return len(ids) > 0, err
}
