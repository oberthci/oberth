package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func issueLeaseScope(id int64) issueScope {
	return issueScope{sql: "id=?", args: []any{id}, in: func(*issueFact) bool { return true }}
}

// Read coordination metadata, not issue bodies. Run evidence is selected on
// the same snapshot. A session's live run keeps every member live; run details
// remain bounded by the reader's repository scope.
func (s *Store) issueWork(ctx context.Context, tx *sql.Tx, scope issueScope, now time.Time) (map[int64]model.IssueLock, error) {
	members, err := readLeaseMembers(ctx, tx, scope)
	if err != nil {
		return nil, err
	}
	out := map[int64]model.IssueLock{}
	if len(members) == 0 {
		return out, nil
	}
	members, err = relatedLeaseMembers(ctx, tx, members)
	if err != nil {
		return nil, err
	}
	if err := s.observeMergedClaims(ctx, tx, members, now); err != nil {
		return nil, err
	}
	runs, err := readLeaseRuns(ctx, tx, members)
	if err != nil {
		return nil, err
	}
	for i := range members {
		stateport.ObserveIssueSession(ctx, members[i].Lock)
	}
	live := liveLeaseRuns(members, runs, scope)
	for _, v := range members {
		if scope.in(&issueFact{repo: v.Repo, upstream: v.Upstream}) {
			out[v.ID] = observedIssueLock(*v.Lock, live, now)
		}
	}
	return out, nil
}

const leaseMembersFrom = `issue_leases l JOIN issues ON issues.id=l.issue_id WHERE l.observed=1 AND issues.state='open' AND `

func readLeaseMembers(ctx context.Context, tx *sql.Tx, scope issueScope) ([]model.Issue, error) {
	return queryLeaseMembers(ctx, tx, leaseMembersFrom+`(`+scope.sql+`)`, scope.args)
}

const relatedLeaseQuery = `json_each(?) k CROSS JOIN issue_leases l INDEXED BY issue_lease_session ON l.agent=json_extract(k.value,'$.agent') AND l.host=json_extract(k.value,'$.host') AND l.released=0 AND l.observed=1 JOIN issues ON issues.id=l.issue_id WHERE issues.state='open' AND json_extract(l.value,'$.owner')=json_extract(k.value,'$.owner')`

func relatedLeaseMembers(ctx context.Context, tx *sql.Tx, visible []model.Issue) ([]model.Issue, error) {
	keys := []map[string]string{}
	ids := map[int64]bool{}
	seen := map[model.IssueSession]bool{}
	for _, v := range visible {
		ids[v.ID] = true
		if v.Lock.EndedAt != nil {
			continue
		}
		key := v.Lock.Session()
		if !seen[key] {
			keys = append(keys, map[string]string{"owner": key.Owner, "agent": key.Agent, "host": key.Host})
			seen[key] = true
		}
	}
	if len(keys) == 0 {
		return visible, nil
	}
	related, err := queryLeaseMembers(ctx, tx, relatedLeaseQuery, []any{encode(keys)})
	if err != nil {
		return nil, err
	}
	for _, v := range related {
		if !ids[v.ID] {
			visible = append(visible, v)
		}
	}
	return visible, nil
}
func queryLeaseMembers(ctx context.Context, tx *sql.Tx, from string, args []any) ([]model.Issue, error) {
	rows, err := tx.QueryContext(ctx, `SELECT issues.id,repo,upstream,state,l.value FROM `+from, args...)
	if err != nil {
		return nil, databaseError(err)
	}
	out := []model.Issue{}
	err = deliveryRows(rows, nil, func(rows *sql.Rows) error {
		var v model.Issue
		var raw string
		if err := rows.Scan(&v.ID, &v.Repo, &v.Upstream, &v.State, &raw); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(raw), &v.Lock); err != nil {
			return refuse(corrupt, err)
		}
		out = append(out, v)
		return nil
	})
	return out, err
}
func readLeaseRuns(ctx context.Context, tx *sql.Tx, members []model.Issue) ([]model.IssueLeaseRun, error) {
	repos := leaseRunRepositories(members)
	rows, err := tx.QueryContext(ctx, `SELECT r.id,p.canonical,r.ref,json_extract(r.origin,'$.actor'),json_extract(r.origin,'$.trigger'),json_extract(r.summary,'$.created_at'),r.status,coalesce(n.value,'[]'),coalesce(json_extract(r.summary,'$.display_reason'),'') FROM runs r JOIN repositories p ON p.id=r.repo_id LEFT JOIN native_steps n ON n.run_id=r.id WHERE r.status IN ('queued','running') AND p.canonical IN (SELECT value FROM json_each(?)) ORDER BY r.sequence DESC`, encode(repos))
	if err != nil {
		return nil, databaseError(err)
	}
	out := []model.IssueLeaseRun{}
	err = deliveryRows(rows, nil, func(rows *sql.Rows) error {
		r, err := scanLeaseRun(rows)
		if err == nil {
			out = append(out, r)
		}
		return err
	})
	return out, err
}
func scanLeaseRun(rows *sql.Rows) (model.IssueLeaseRun, error) {
	var r model.IssueLeaseRun
	var stamp, steps, reason string
	var status stepmodel.RunStatus
	if err := rows.Scan(&r.ID, &r.Repo, &r.Ref, &r.Actor, &r.Trigger, &stamp, &status, &steps, &reason); err != nil {
		return r, err
	}
	var err error
	r.CreatedAt, err = time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return r, err
	}
	var projection []stepmodel.RunStep
	if err = json.Unmarshal([]byte(steps), &projection); err != nil {
		return r, err
	}
	r.State = stateport.IssueLeaseRunState(status, projection, reason)
	r.Step, r.ActivityAt = stateport.IssueLeaseRunActivity(projection, r.CreatedAt, r.State)
	return r, nil
}
func liveLeaseRuns(members []model.Issue, runs []model.IssueLeaseRun, scope issueScope) map[string]model.IssueLeaseRun {
	live := map[string]model.IssueLeaseRun{}
	for _, r := range runs {
		for _, v := range members {
			if r.Keeps(v) {
				rememberLeaseRun(live, v.Lock.Session().Key(), r, scope)
			}
		}
	}
	return live
}
func rememberLeaseRun(live map[string]model.IssueLeaseRun, key string, r model.IssueLeaseRun, scope issueScope) {
	previous, ok := live[key]
	visible := scope.in(&issueFact{repo: r.Repo, upstream: upstreamOf(r.Repo)})
	if ok && (previous.ID != "" || !visible) {
		return
	}
	if !visible {
		r.ID = ""
		r.State = ""
		r.Step = ""
		r.ActivityAt = time.Time{}
	}
	live[key] = r
}
func observedIssueLock(lock model.IssueLock, live map[string]model.IssueLeaseRun, now time.Time) model.IssueLock {
	if r, ok := live[lock.Session().Key()]; ok && lock.EndedAt == nil {
		lock.RunLive = true
		lock.RunID = r.ID
		lock.RunState = r.State
		lock.RunStep, lock.RunActivity = r.Step, r.ActivityAt
	}
	lock.SecondsLeft = lock.Remaining(now)
	return lock
}

func upstreamOf(repo string) string {
	for i, c := range repo {
		if c == '/' {
			return repo[:i]
		}
	}
	return repo
}

func (s *Store) renewIssueLease(ctx context.Context, tx *sql.Tx, issue model.Issue) error {
	session := issue.Lock.Session()
	_, err := tx.ExecContext(ctx, `UPDATE issue_leases SET value=json_set(value,'$.expires_at',?) WHERE released=0 AND observed=1 AND json_extract(value,'$.ended_at') IS NULL AND agent=? AND host=? AND json_extract(value,'$.owner')=? AND issue_id!=? AND coalesce(json_extract(value,'$.lease_session'),'')=?`, issue.Lock.ExpiresAt.UTC().Format(time.RFC3339Nano), session.Agent, session.Host, session.Owner, issue.ID, issue.Lock.SessionRef)
	return databaseError(err)
}

// The existing selection/totals machinery consumes the same working and stale
// observation as get/get-many. There are no expiry writes on this path.
func (l issueList) workSet(set string, args []any, now time.Time) (string, []any) {
	observations := map[int64]map[string]any{}
	for id, lock := range l.work {
		observations[id] = map[string]any{"live": lock.Live(now), "stale": lock.Stale(now), "agent": lock.Session().Key()}
	}
	query := `WITH work AS MATERIALIZED (SELECT cast(key AS INTEGER) id,json_extract(value,'$.live') live,json_extract(value,'$.stale') stale,json_extract(value,'$.agent') agent FROM json_each(?))
 SELECT i.id,i.value,i.state,i.work_status,CASE WHEN json_extract(i.value,'$.work_status')='active' AND w.id IS NOT NULL THEN i.state='open' AND w.stale ELSE i.stale END stale,coalesce(w.live,0) working,w.agent lease_agent
 FROM (` + set + `) i LEFT JOIN work w ON w.id=i.id`
	return l.viewSet(query, append([]any{encode(observations)}, args...))
}

func leaseRunRepositories(members []model.Issue) []string {
	repos := []string{}
	for _, v := range members {
		for _, repo := range append([]string{v.Repo}, v.Lock.Repos...) {
			if repo != "" && !slices.Contains(repos, repo) {
				repos = append(repos, repo)
			}
		}
		for _, branch := range v.Lock.Branches {
			if repo, _, ok := strings.Cut(branch, ":"); ok && !slices.Contains(repos, repo) {
				repos = append(repos, repo)
			}
		}
	}
	return repos
}

// Lease reads need only linked branch keys and the delivery floor, never bodies
// or a refresh of the authored-facts cache while holding the writer.
// Merge derivation applies only to fix branches naming this issue.
func leaseBranchFacts(ctx context.Context, tx *sql.Tx, ids []int64) ([]issueFact, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,repo,upstream,json_extract(value,'$.branch'),max(julianday(json_extract(value,'$.created_at')),coalesce(julianday(json_extract(value,'$.reopened_at')),0)) FROM issues WHERE id IN (SELECT value FROM json_each(?)) AND json_extract(value,'$.kind')='manual' AND json_extract(value,'$.branch')!=''`, encode(ids))
	if err != nil {
		return nil, databaseError(err)
	}
	var facts []issueFact
	err = deliveryRows(rows, nil, func(rows *sql.Rows) error {
		f := issueFact{kind: "manual", state: "open"}
		if err := rows.Scan(&f.id, &f.repo, &f.upstream, &f.branch, &f.floor); err != nil {
			return err
		}
		ids, claimable := model.FixBranchIssues(f.branch)
		if claimable && slices.Contains(ids, f.id) {
			facts = append(facts, f)
		}
		return nil
	})
	return facts, err
}

func (s *Store) observeMergedClaims(ctx context.Context, tx *sql.Tx, members []model.Issue, now time.Time) error {
	ids := make([]int64, 0, len(members))
	for _, v := range members {
		ids = append(ids, v.ID)
	}
	merged, err := s.mergedLeaseIssues(ctx, tx, ids)
	if err != nil {
		return err
	}
	for i := range members {
		if merged[members[i].ID] {
			members[i].Lock.EndedAt = &now
		}
	}

	return nil
}

func (s *Store) mergedLeaseIssues(ctx context.Context, tx *sql.Tx, ids []int64) (map[int64]bool, error) {
	facts, err := leaseBranchFacts(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	facts, _, err = s.snapshotDelivery(ctx, tx, facts, issueScope{in: func(*issueFact) bool { return true }})
	if err != nil {
		return nil, err
	}
	merged := map[int64]bool{}
	for _, f := range facts {
		merged[f.id] = f.finished()
	}
	return merged, nil
}
