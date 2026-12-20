package store

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func scopedIssuePredicate(scope stateport.IssueScope) (string, []any) {
	p, a := repositoryScopePredicate("repo", "upstream", scope.Upstreams)
	p = "(" + p + " AND upstream NOT IN ('','global'))"
	if scope.Global {
		p += " OR upstream IN ('','global')"
	}
	return "(" + p + ")", a
}

// ScopedIssue filters ownership before decoding the requested body.
func (s *Store) ScopedIssue(ctx context.Context, scope stateport.IssueScope, id int64) (model.Issue, error) {
	tx, err := s.readers.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return model.Issue{}, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	p, a := scopedIssuePredicate(scope)
	var body, memberships string
	err = tx.QueryRowContext(ctx, `SELECT value,`+issueMembershipJSON+` FROM issues i WHERE id=? AND `+p, append([]any{id}, a...)...).Scan(&body, &memberships)
	var v model.Issue
	if err != nil {
		return v, databaseError(err)
	}
	if err = json.Unmarshal([]byte(body), &v); err != nil {
		return v, undecodable(issueRecord, err)
	}
	if err = decodeMemberships(memberships, &v); err != nil {
		return v, err
	}
	if err = readIssueLease(ctx, tx, &v); err != nil {
		return v, err
	}
	if v.Lock != nil {
		leaseScope := upstreamIssueScope(scope)
		leaseScope.sql += " AND id=?"
		leaseScope.args = append(leaseScope.args, id)
		work, e := s.issueWork(ctx, tx, leaseScope, s.options.Clock())
		if e != nil {
			return v, e
		}
		if lock, ok := work[v.ID]; ok {
			v.Lock = &lock
		}
	}
	facts, err := readIssueFacts(ctx, tx, []int64{id})
	if err != nil {
		return v, databaseError(err)
	}
	running, err := issueRunning(ctx, tx, upstreamIssueScope(scope), facts)
	if err != nil {
		return v, err
	}
	v.RunAgent, v.RunLive = running[id]
	err = readClosedBy(ctx, tx, &v)
	return v, err
}

// IssueDelivery observes the visible branches among ids against one evidence
// snapshot; an issue without one has no entry, and evidence that cannot be
// read in time is "unknown".
func (s *Store) IssueDelivery(ctx context.Context, scope stateport.IssueScope, ids []int64) (map[int64]string, error) {
	tx, err := s.readers.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	facts, err := readIssueFacts(ctx, tx, ids)
	if err != nil {
		return nil, databaseError(err)
	}
	set := upstreamIssueScope(scope)
	evidenceCtx, cancel := context.WithTimeout(ctx, s.options.IssueDeliveryBudget)
	defer cancel()
	_, delivery, err := s.snapshotDelivery(evidenceCtx, tx, facts, set)
	if err != nil {
		delivery = map[int64]string{}
		for _, f := range facts {
			if f.visibleDelivery(set) {
				delivery[f.id] = "unknown"
			}
		}
	}
	return delivery, nil
}

// RunIssues returns at most 50 open issue references, scoped before matching a branch.
func (s *Store) RunIssues(ctx context.Context, scope stateport.IssueScope, branch stateport.IssueBranch) ([]model.Issue, error) {
	predicate, args := scopedIssuePredicate(scope)
	rows, err := s.readers.QueryContext(ctx, `SELECT id,json_extract(value,'$.title'),coalesce(json_extract(value,'$.short_title'),'') FROM issues WHERE `+predicate+` AND repo=? AND json_extract(value,'$.branch')=? AND state='open' ORDER BY id DESC LIMIT 50`, append(args, branch.Repo, branch.Ref)...)
	if err != nil {
		return nil, databaseError(err)
	}
	defer rows.Close()
	out := []model.Issue{}
	for rows.Next() {
		var issue model.Issue
		if err := rows.Scan(&issue.ID, recordField[string]{issueRecord, &issue.Title}, &issue.ShortTitle); err != nil {
			return nil, databaseError(err)
		}
		out = append(out, issue)
	}
	return out, databaseError(rows.Err())
}
