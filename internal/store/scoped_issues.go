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
	var body string
	err = tx.QueryRowContext(ctx, `SELECT value FROM issues WHERE id=? AND `+p, append([]any{id}, a...)...).Scan(&body)
	var v model.Issue
	if err != nil {
		return v, databaseError(err)
	}
	if err = json.Unmarshal([]byte(body), &v); err != nil {
		return v, refuse(corrupt, err)
	}
	set := upstreamIssueScope(scope)
	f := issueFact{id: v.ID, kind: string(v.Kind), repo: v.Repo, upstream: v.Upstream, branch: v.Branch}
	if f.visibleBranch(set) {
		evidenceCtx, cancel := context.WithTimeout(ctx, issueDeliveryBudget)
		defer cancel()
		facts, err := readIssueFacts(evidenceCtx, tx, []int64{id})
		if err == nil {
			_, delivery, e := s.snapshotDelivery(evidenceCtx, tx, facts, set)
			err = e
			v.Delivery = delivery[id]
		}
		if err != nil {
			v.Delivery = "unknown"
		}
	}
	return v, nil
}
