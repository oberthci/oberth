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
// the same snapshot. A live run keeps only its covered claims live; the
// session roster still shows its latest run. Run details remain bounded by
// the reader's repository scope.
func (s *Store) issueWork(ctx context.Context, tx *sql.Tx, scope issueScope, now time.Time) (map[int64]model.IssueLock, error) {
	return (issueList{tx: tx, now: now}).readWork(ctx, s, scope)
}

func (l issueList) readWork(ctx context.Context, s *Store, scope issueScope) (map[int64]model.IssueLock, error) {
	members, err := readLeaseMembers(ctx, l.tx, scope)
	if err != nil {
		return nil, err
	}
	out := map[int64]model.IssueLock{}
	if len(members) == 0 {
		return out, nil
	}
	members, err = relatedLeaseMembers(ctx, l.tx, members)
	if err != nil {
		return nil, err
	}
	for i := range members {
		stateport.ObserveIssueSession(ctx, members[i].Lock)
	}
	if err := l.observeMergedClaims(ctx, s, members); err != nil {
		return nil, err
	}
	runs, err := readLeaseRuns(ctx, l.tx, members)
	if err != nil {
		return nil, err
	}
	sessions, covering, live := liveLeaseRuns(members, runs, scope)
	for _, v := range members {
		if scope.in(&issueFact{repo: v.Repo, upstream: v.Upstream}) {
			out[v.ID] = l.observedIssueLock(*v.Lock, sessions, covering[v.ID], live[v.ID])
		}
	}
	return out, nil
}

// Observed leases lead through issue_lease_observation, also after ANALYZE.
const leaseMembersFrom = `issue_leases l CROSS JOIN issues ON issues.id=l.issue_id WHERE l.observed=1 AND issues.state='open' AND `

func readLeaseMembers(ctx context.Context, tx *sql.Tx, scope issueScope) ([]model.Issue, error) {
	return queryLeaseMembers(ctx, tx, leaseMembersFrom+`(`+scope.sql+`)`, scope.args)
}

const relatedLeaseQuery = `json_each(?) k CROSS JOIN issue_leases l INDEXED BY issue_lease_session ON l.agent=json_extract(k.value,'$.agent') AND l.host=json_extract(k.value,'$.host') AND l.released=0 AND l.observed=1 CROSS JOIN issues ON issues.id=l.issue_id WHERE issues.state='open' AND json_extract(l.value,'$.owner')=json_extract(k.value,'$.owner')`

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
		var raw sql.NullString
		if err := rows.Scan(&v.ID, &v.Repo, &v.Upstream, &v.State, &raw); err != nil {
			return err
		}
		// Both current and historical members carry their lease in Lock.
		if err := decodeIssueLease(&v, raw, false); err != nil {
			return err
		}
		out = append(out, v)
		return nil
	})
	return out, err
}

const leaseRunsQuery = `SELECT r.id,p.canonical,r.ref,json_extract(r.origin,'$.actor'),json_extract(r.origin,'$.trigger'),json_extract(r.summary,'$.created_at'),r.status,coalesce(n.value,'[]'),coalesce(json_extract(r.summary,'$.display_reason'),''),r.sequence FROM runs r CROSS JOIN repositories p ON p.id=r.repo_id LEFT JOIN native_steps n ON n.run_id=r.id WHERE r.status IN ('queued','running') AND p.canonical IN (SELECT value FROM json_each(?)) ORDER BY r.sequence DESC`

func readLeaseRuns(ctx context.Context, tx *sql.Tx, members []model.Issue) ([]model.IssueLeaseRun, error) {
	repos := leaseRunRepositories(members)
	rows, err := tx.QueryContext(ctx, leaseRunsQuery, encode(repos))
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

// Both live runs and retained completions start with the same run fields.
func scanLeaseRunFields(rows *sql.Rows, r *model.IssueLeaseRun, extra ...any) error {
	var stamp string
	fields := []any{&r.ID, &r.Repo, &r.Ref, recordField[string]{runRecord, &r.Actor},
		recordField[string]{runRecord, &r.Trigger}, recordField[string]{runRecord, &stamp}}
	if err := rows.Scan(append(fields, extra...)...); err != nil {
		return err
	}
	var err error
	r.CreatedAt, err = time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return undecodable(runRecord, err)
	}
	return nil
}

func scanLeaseRun(rows *sql.Rows) (model.IssueLeaseRun, error) {
	var r model.IssueLeaseRun
	var steps, reason string
	var status stepmodel.RunStatus
	if err := scanLeaseRunFields(rows, &r, &status, &steps, &reason, &r.Sequence); err != nil {
		return r, err
	}
	var projection []stepmodel.RunStep
	if err := json.Unmarshal([]byte(steps), &projection); err != nil {
		return r, undecodable(stepsRecord, err)
	}
	r.State = stateport.IssueLeaseRunState(status, projection, reason)
	r.Step, r.ActivityAt = stateport.IssueLeaseRunActivity(projection, r.CreatedAt, r.State)
	return r, nil
}

// liveLeaseRuns selects visible roster runs per session and covering runs per
// issue. Separate liveness retains the write fence for covering runs outside
// the reader's repository scope without exposing their details.
func liveLeaseRuns(members []model.Issue, runs []model.IssueLeaseRun, scope issueScope) (map[string]*model.IssueLeaseRun, map[int64]*model.IssueLeaseRun, map[int64]bool) {
	sessions := map[string]*model.IssueLeaseRun{}
	covering := map[int64]*model.IssueLeaseRun{}
	live := map[int64]bool{}
	for _, r := range runs {
		var visible *model.IssueLeaseRun
		if scope.in(&issueFact{repo: r.Repo, upstream: upstreamOf(r.Repo)}) {
			visible = &r
		}
		for _, v := range members {
			if !r.Keeps(v) {
				continue
			}
			key := v.Lock.Session().Key()
			previous, found := sessions[key]
			if !found || (visible != nil && visible.NewerThan(previous)) {
				sessions[key] = visible
			}
			live[v.ID] = true
			if visible != nil && visible.NewerThan(covering[v.ID]) {
				covering[v.ID] = visible
			}
		}
	}
	return sessions, covering, live
}

func (l issueList) observedIssueLock(lock model.IssueLock, sessions map[string]*model.IssueLeaseRun, covering *model.IssueLeaseRun, covered bool) model.IssueLock {
	if visible, live := sessions[lock.Session().Key()]; live && lock.EndedAt == nil {
		lock.AgentRun = visible
		lock.RunLive = covered
		if covering != nil {
			lock.RunID, lock.RunState = covering.ID, covering.State
		}
	}
	lock.SecondsLeft = lock.Remaining(l.now)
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
	// Only extend unexpired base leases. Covering runs keep their own claims live.
	// Strip the UTC suffix so a whole second sorts before its fractional part.
	renewed := strings.TrimSuffix(issue.Lock.RenewedAt().UTC().Format(time.RFC3339Nano), "Z")
	_, err := tx.ExecContext(ctx, `UPDATE issue_leases SET value=json_set(value,'$.expires_at',?)
WHERE released=0 AND observed=1 AND json_extract(value,'$.ended_at') IS NULL
AND agent=? AND host=? AND json_extract(value,'$.owner')=? AND issue_id!=?
AND coalesce(json_extract(value,'$.lease_session'),'')=?
AND rtrim(json_extract(value,'$.expires_at'),'Z')>?`,
		issue.Lock.ExpiresAt.UTC().Format(time.RFC3339Nano), session.Agent, session.Host, session.Owner, issue.ID, issue.Lock.SessionRef, renewed)
	return databaseError(err)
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
		if leaseBranchFact(f) {
			facts = append(facts, f)
		}
		return nil
	})
	return facts, err
}

func (l issueList) observeMergedClaims(ctx context.Context, s *Store, members []model.Issue) error {
	ids := make([]int64, 0, len(members))
	for _, v := range members {
		ids = append(ids, v.ID)
	}
	var merged map[int64]time.Time
	var err error
	if l.facts == nil {
		merged, err = s.mergedLeaseIssues(ctx, l.tx, ids)
	} else {
		branches := []issueFact{}
		membersByID := map[int64]bool{}
		for _, id := range ids {
			membersByID[id] = true
		}
		for _, f := range l.facts {
			if !membersByID[f.id] {
				continue
			}
			if f.malformed {
				return undecodable(issueRecord, nil)
			}
			if leaseBranchFact(f) {
				branches = append(branches, f)
			}
		}
		merged, err = s.mergedLeaseFacts(ctx, l.tx, branches)
	}
	if err != nil {
		return err
	}
	for i := range members {
		if at, ok := merged[members[i].ID]; ok {
			members[i].Lock.ObserveMerge(at)
		}
	}

	return nil
}

func (s *Store) mergedLeaseIssues(ctx context.Context, tx *sql.Tx, ids []int64) (map[int64]time.Time, error) {
	facts, err := leaseBranchFacts(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	return s.mergedLeaseFacts(ctx, tx, facts)
}

func (s *Store) mergedLeaseFacts(ctx context.Context, tx *sql.Tx, facts []issueFact) (map[int64]time.Time, error) {
	evidence, err := s.snapshotIssueEvidence(ctx, tx, facts, issueScope{in: func(*issueFact) bool { return true }})
	if err != nil {
		return nil, err
	}
	merged := map[int64]time.Time{}
	for _, f := range facts {
		if f.state != string(model.IssueOpen) || !f.floor.Valid {
			continue
		}
		refs := evidence[f.repo]
		branch, batch := refs[f.branch], refs[model.IssueDeliveryKey(f.id)]
		if max(branch.landed, batch.landed) > f.floor.Float64 {
			merged[f.id] = firstLandingAfter(f.floor.Float64, branch, batch)
		}
	}
	return merged, nil
}

func leaseBranchFact(f issueFact) bool {
	ids, _ := model.FixBranchIssues(f.branch)
	return f.kind == "manual" && f.branch != "" && slices.Contains(ids, f.id)
}
