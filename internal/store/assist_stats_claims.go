package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// Claim liveness comes from the same observation as issue lists. The current
// lease store has explicit, push-backed and run-backed claims.
func (s *Store) statsClaims(ctx context.Context, tx *sql.Tx, f stateport.AssistStatsFilter) (*model.ClaimStats, error) {
	out := stateport.NewClaimStats()
	scope := repositoryIssueScope(f.Repositories)
	scope.sql = "(" + scope.sql + ") AND l.released=0"
	work, err := s.issueWork(ctx, tx, scope, f.Until)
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

// The claim window bounds the read: run_hold_candidates yields the runs with
// no completion time and those finished since the window start, which lead
// the joins so statistics cannot turn the read into a history walk.
const statsClaimRunEndsQuery = `SELECT r.id,p.canonical,r.ref,json_extract(r.origin,'$.actor'),json_extract(r.origin,'$.trigger'),json_extract(r.summary,'$.created_at'),json_extract(r.summary,'$.finished_at')
FROM (SELECT sequence FROM runs INDEXED BY run_hold_candidates WHERE ` + holdCandidateFinish + ` IS NULL
UNION ALL SELECT sequence FROM runs INDEXED BY run_hold_candidates WHERE ` + holdCandidateFinish + `>=?) AS candidates
CROSS JOIN runs r ON r.sequence=candidates.sequence CROSS JOIN repositories p ON p.id=r.repo_id
WHERE r.status IN ('passed','failed','cancelled') AND p.canonical IN (SELECT value FROM json_each(?))
AND (json_extract(r.summary,'$.finished_at') IS NULL OR julianday(json_extract(r.summary,'$.finished_at'))>=julianday(?))`

// statsClaimWindow returns the query arguments for completions since start.
// The index bound starts a second early; julianday keeps the exact window.
func statsClaimWindow(members []model.Issue, start time.Time) []any {
	bound := strings.TrimSuffix(start.Add(-time.Second).UTC().Format(time.RFC3339Nano), "Z")
	return []any{bound, encode(leaseRunRepositories(members)), start.Format(time.RFC3339Nano)}
}

// Read retained completions on the same snapshot, including session siblings
// outside the display scope. Only an aggregate count is returned to the caller.
func statsClaimRunEnds(ctx context.Context, tx *sql.Tx, members []model.Issue, now time.Time) (map[model.IssueSession]time.Time, error) {
	ends := map[model.IssueSession]time.Time{}
	if len(members) == 0 {
		return ends, nil
	}
	rows, err := tx.QueryContext(ctx, statsClaimRunEndsQuery, statsClaimWindow(members, now.Add(-24*time.Hour))...)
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
			return undecodable(runRecord, err)
		}
		var end *time.Time
		if finished.Valid {
			at, err := time.Parse(time.RFC3339Nano, finished.String)
			if err != nil {
				return undecodable(runRecord, err)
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
