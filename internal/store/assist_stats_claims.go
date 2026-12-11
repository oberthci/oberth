package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// Claim liveness comes from the same observation as issue lists. The current
// lease store has explicit and run-backed claims; no push-backed claim producer.
func statsClaims(ctx context.Context, tx *sql.Tx, f stateport.AssistStatsFilter) (*model.ClaimStats, error) {
	out := stateport.NewClaimStats()
	scope := repositoryIssueScope(f.Repositories)
	scope.sql = "(" + scope.sql + ") AND l.released=0"
	work, err := issueWork(ctx, tx, scope, f.Until)
	if err != nil {
		return nil, err
	}
	members, err := readLeaseMembers(ctx, tx, scope)
	if err != nil {
		return nil, err
	}
	members, err = relatedLeaseMembers(ctx, tx, members)
	if err != nil {
		return nil, err
	}
	for _, member := range members {
		stateport.ObserveIssueSession(ctx, member.Lock)
	}
	ends, err := statsClaimRunEnds(ctx, tx, members, f.Until)
	if err != nil {
		return nil, err
	}
	for _, lock := range work {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !stateport.ObserveClaimStats(&out, lock, f.Until, ends) {
			return nil, nil
		}
	}
	return &out, nil
}

// Read retained completions on the same snapshot, including session siblings
// outside the display scope. Only an aggregate count is returned to the caller.
func statsClaimRunEnds(ctx context.Context, tx *sql.Tx, members []model.Issue, now time.Time) (map[model.IssueSession]time.Time, error) {
	ends := map[model.IssueSession]time.Time{}
	if len(members) == 0 {
		return ends, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT r.id,p.canonical,r.ref,json_extract(r.origin,'$.actor'),json_extract(r.origin,'$.trigger'),json_extract(r.summary,'$.created_at'),json_extract(r.summary,'$.finished_at') FROM runs r JOIN repositories p ON p.id=r.repo_id WHERE r.status IN ('passed','failed','cancelled') AND p.canonical IN (SELECT value FROM json_each(?)) AND (json_extract(r.summary,'$.finished_at') IS NULL OR julianday(json_extract(r.summary,'$.finished_at'))>=julianday(?))`, encode(leaseRunRepositories(members)), now.Add(-24*time.Hour).Format(time.RFC3339Nano))
	if err != nil {
		return nil, databaseError(err)
	}
	err = deliveryRows(rows, nil, func(rows *sql.Rows) error {
		var run model.IssueLeaseRun
		var created string
		var finished sql.NullString
		if err := rows.Scan(&run.ID, &run.Repo, &run.Ref, &run.Actor, &run.Trigger, &created, &finished); err != nil {
			return err
		}
		run.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
		if err != nil {
			return err
		}
		var end *time.Time
		if finished.Valid {
			at, err := time.Parse(time.RFC3339Nano, finished.String)
			if err != nil {
				return err
			}
			if at.After(now) {
				return nil
			}
			end = &at
		}
		stateport.ObserveClaimRunEnd(ends, members, run, end)
		return nil
	})
	return ends, err
}
