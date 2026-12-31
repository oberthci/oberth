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
 tag_only INTEGER NOT NULL,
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

// Project authenticated parked and admitted refs. Guard each JSON boundary
// even when SQLite flattens the query. Leave unreadable history untouched.
const backfillPushers = `
WITH receipts AS (
 SELECT repo_id,CASE WHEN json_valid(CAST(binding AS TEXT)) THEN CAST(binding AS TEXT) END AS body
 FROM receives JOIN repositories ON repositories.id=receives.repo_id
), refs AS (
 SELECT repo_id,json_extract(body,'$.Actor.identity') AS who,CASE WHEN j.type='object' THEN j.value END AS item
 FROM receipts,json_each(body,'$.Received') j
 WHERE json_type(body,'$.Received')='array' AND json_type(body,'$.Actor.identity')='text'
)
INSERT INTO commit_pushers(repo_id,sha,actor,tag_only)
 SELECT repo_id,coalesce(nullif(json_extract(item,'$.commit_sha'),''),json_extract(item,'$.object_sha')) AS sha,who,
 min(coalesce(json_extract(item,'$.ref') GLOB 'refs/tags/*',0))
 FROM refs WHERE trim(who)<>'' AND json_type(item,'$.object_sha')='text' AND json_extract(item,'$.object_sha')<>''
 AND coalesce(json_type(item,'$.commit_sha'),'null') IN ('text','null')
 GROUP BY repo_id,sha,who;`

// Keep tag pushers in review checks. Only live confirmation excludes a
// tag-only actor. A later tag can never erase an earlier branch push.
const recordPusher = `INSERT INTO commit_pushers(repo_id,sha,actor,tag_only) VALUES(?,?,?,? GLOB 'refs/tags/*')
 ON CONFLICT DO UPDATE SET tag_only=0 WHERE tag_only AND NOT excluded.tag_only`

// Original run actors also cover admissions without a received ref.
const commitPushers = `SELECT actor,tag_only FROM commit_pushers
 WHERE repo_id=(SELECT id FROM repositories WHERE canonical=?1) AND sha=?2
 UNION ALL SELECT json_extract(origin,'$.actor'),ref GLOB 'refs/tags/*' FROM runs
 WHERE json_extract(summary,'$.commit_sha')=?2 AND repo_id=(SELECT id FROM repositories WHERE canonical=?1)
 AND coalesce(json_extract(origin,'$.rerun_of'),'')=''`

type commitActor struct{ repo, sha, actor string }

func (v commitActor) pushed(ctx context.Context, db protocolReader, includeTags bool) (bool, error) {
	var pushed bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM (`+commitPushers+`) WHERE actor=?3 AND (?4 OR NOT tag_only))`, v.repo, v.sha, v.actor, includeTags).Scan(&pushed)
	return pushed, databaseError(err)
}

func (s *Store) PushedCommit(ctx context.Context, repo, sha, actor string) (bool, error) {
	return (commitActor{repo, sha, actor}).pushed(ctx, s.readers, true)
}

// Check in the promotion write transaction. Later pushes can disqualify a
// reviewer, and a later verdict by that reviewer replaces their earlier one.
func requireReview(ctx context.Context, tx *sql.Tx, repo, sha string) error {
	var approved bool
	err := tx.QueryRowContext(ctx, `WITH latest AS (
      SELECT max(id) AS id FROM reviews WHERE repo=?1 AND sha=?2 GROUP BY json_extract(value,'$.reviewer')
    ) SELECT EXISTS(SELECT 1 FROM latest JOIN reviews USING(id)
      WHERE json_extract(value,'$.verdict')='ok' AND json_extract(value,'$.reviewer')!=''
      AND json_extract(value,'$.reviewer') NOT IN (SELECT actor FROM (`+commitPushers+`)))`, repo, sha).Scan(&approved)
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
		pushed, err := (commitActor{v.Repo, v.SHA, a.Actor}).pushed(ctx, tx, true)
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
