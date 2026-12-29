package store

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

const reviewSchema = `
CREATE TABLE reviews (
 id INTEGER PRIMARY KEY,
 repo TEXT NOT NULL REFERENCES repositories(canonical),
 sha TEXT NOT NULL,
 issue_id INTEGER NOT NULL,
 value TEXT NOT NULL
);
CREATE INDEX review_commit ON reviews(repo,sha,id DESC);
CREATE INDEX review_issue ON reviews(repo,issue_id,id DESC) WHERE issue_id>0;
`

func (s *Store) RecordReview(ctx context.Context, a stateport.Action, v stepmodel.Review) error {
	return s.change(ctx, mutation{a.Actor, "review.record", "run", v.RunID, v.Verdict}, func(tx *sql.Tx) error {
		if v.IssueID != 0 {
			issue, err := readIssue(ctx, tx, v.IssueID)
			if err != nil {
				return err
			}
			if issue.Repo != v.Repo {
				return refuse(missing, nil)
			}
		}
		// Another push or a rerun of the same commit cannot confer review authority.
		var pushed bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM runs
   WHERE json_extract(summary,'$.commit_sha')=? AND repo_id=(SELECT id FROM repositories WHERE canonical=?)
   AND json_extract(origin,'$.actor')=? AND coalesce(json_extract(origin,'$.rerun_of'),'')='')`, v.SHA, v.Repo, a.Actor).Scan(&pushed)
		if err != nil {
			return databaseError(err)
		}
		if pushed {
			return stateport.SelfReviewError()
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO reviews(repo,sha,issue_id,value) VALUES(?,?,?,?)", v.Repo, v.SHA, v.IssueID, encode(v))
		return databaseError(err)
	}, a.Events...)
}

func (s *Store) Reviews(ctx context.Context, repo, sha string, issue int64) (stepmodel.ReviewPage, error) {
	var out stepmodel.ReviewPage
	query := "SELECT value FROM reviews WHERE repo=? AND sha=?"
	var key any = sha
	if issue > 0 {
		query = "SELECT value FROM reviews WHERE repo=? AND issue_id>0 AND issue_id=?"
		key = issue
	}
	rows, err := s.readers.QueryContext(ctx, query+" ORDER BY id DESC LIMIT ?", repo, key, stepmodel.ReviewLimit+1)
	if err != nil {
		return out, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if len(out.Reviews) == stepmodel.ReviewLimit {
			out.MoreReviews = true
			break
		}
		var body []byte
		if err = rows.Scan(&body); err != nil {
			return out, databaseError(err)
		}
		var v stepmodel.Review
		if err = json.Unmarshal(body, &v); err != nil {
			return out, undecodable("review", err)
		}
		out.Reviews = append(out.Reviews, v)
	}
	return out, databaseError(rows.Err())
}
