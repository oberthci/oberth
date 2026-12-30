package store

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

const reviewSchema = `
CREATE TABLE commit_pushers (
 repo_id INTEGER NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
 sha TEXT NOT NULL,
 actor TEXT NOT NULL,
 PRIMARY KEY(repo_id,sha,actor)
) WITHOUT ROWID;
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

// Project accepted refs once, including parked pushes before this upgrade.
// The receive envelope carries the authenticated identity for every ref.
const backfillPushers = `
INSERT INTO commit_pushers(repo_id,sha,actor)
 SELECT DISTINCT repo_id,coalesce(nullif(json_extract(ref.value,'$.commit_sha'),''),json_extract(ref.value,'$.object_sha')),
 json_extract(r.binding,'$.Actor.identity') FROM receives r,json_each(CAST(r.binding AS TEXT),'$.Received') ref
 WHERE json_extract(ref.value,'$.object_sha')<>'';`

// Bind the repository and full SHA as parameters 1 and 2 throughout.
// Original run actors also cover admissions without a received ref.
const commitPushers = `SELECT actor FROM commit_pushers
 WHERE repo_id=(SELECT id FROM repositories WHERE canonical=?1) AND sha=?2
 UNION ALL SELECT json_extract(origin,'$.actor') FROM runs
 WHERE json_extract(summary,'$.commit_sha')=?2 AND repo_id=(SELECT id FROM repositories WHERE canonical=?1)
 AND coalesce(json_extract(origin,'$.rerun_of'),'')=''`

type commitActor struct{ repo, sha, actor string }

func (v commitActor) pushed(ctx context.Context, db protocolReader) (bool, error) {
	var pushed bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM (`+commitPushers+`) WHERE actor=?3)`, v.repo, v.sha, v.actor).Scan(&pushed)
	return pushed, databaseError(err)
}

func (s *Store) PushedCommit(ctx context.Context, repo, sha, actor string) (bool, error) {
	return (commitActor{repo, sha, actor}).pushed(ctx, s.readers)
}

// Check in the promotion write transaction. Later pushes can disqualify a
// reviewer, and a later verdict by that reviewer replaces their earlier one.
func requireReview(ctx context.Context, tx *sql.Tx, repo, sha string) error {
	var approved bool
	err := tx.QueryRowContext(ctx, `WITH latest AS (
      SELECT max(id) AS id FROM reviews WHERE repo=?1 AND sha=?2 GROUP BY json_extract(value,'$.reviewer')
    ) SELECT EXISTS(SELECT 1 FROM latest JOIN reviews USING(id)
      WHERE json_extract(value,'$.verdict')='ok' AND json_extract(value,'$.reviewer')!=''
      AND json_extract(value,'$.reviewer') NOT IN (`+commitPushers+`))`, repo, sha).Scan(&approved)
	if err != nil {
		return databaseError(err)
	}
	if !approved {
		return stateport.MissingReviewError()
	}
	return nil
}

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
		pushed, err := (commitActor{v.Repo, v.SHA, a.Actor}).pushed(ctx, tx)
		if err != nil {
			return err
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
