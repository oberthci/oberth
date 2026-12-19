package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// The authorized issue and matching event ownership fence historical events too:
// moving an issue never grants its reader access to the former repository.
func (s *Store) issueAllActivity(ctx context.Context, q stateport.IssueActivityQuery) ([]model.IssueActivity, error) {
	v, err := s.ScopedIssue(ctx, q.Scope, q.IssueID)
	if err != nil {
		return nil, err
	}
	q.Repo, q.Ref = v.Repo, v.Branch
	out := []model.IssueActivity{}
	if v.Repo != "" {
		if v.Branch != "" {
			out, err = s.issueBranchActivity(ctx, q)
			if err != nil {
				return nil, err
			}
		}
		delivery, err := s.issueDeliveryActivity(ctx, v.Repo, v.Branch, v.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, delivery...)
	}
	rows, err := s.readers.QueryContext(ctx, `SELECT e.value FROM events e WHERE e.repo=? AND (e.kind='issue.updated' OR (e.kind IN ('issue.leased','issue.released') AND EXISTS (SELECT 1 FROM json_each(e.value,'$.data') AS d WHERE json_extract(d.value,'$.kind')='holder'))) AND json_extract(e.value,'$.issue_id')=? AND coalesce(json_extract(e.value,'$.repo'),'')=? AND coalesce(json_extract(e.value,'$.upstream'),'')=? ORDER BY e.id DESC LIMIT ?`, stateport.EventScope(model.AgentEvent{Repo: v.Repo, Upstream: v.Upstream}), v.ID, v.Repo, v.Upstream, model.IssueActivityLimit)
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var raw string
		var e model.AgentEvent
		if err = rows.Scan(&raw); err != nil {
			return nil, databaseError(err)
		}
		if err = json.Unmarshal([]byte(raw), &e); err != nil {
			return nil, undecodable(eventRecord, err)
		}
		out = append(out, stateport.IssueEventActivity(e)...)
	}
	slices.SortStableFunc(out, func(a, b model.IssueActivity) int { return b.Time.Compare(a.Time) })
	return out[:min(model.IssueActivityLimit, len(out))], databaseError(rows.Err())
}

func (s *Store) issueDeliveryActivity(ctx context.Context, repo, ref string, id int64) ([]model.IssueActivity, error) {
	tx, err := s.readers.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	evidence, err := s.snapshotRepositoryEvidence(ctx, tx, []string{repo})
	if err != nil {
		return nil, err
	}
	rows := slices.Clone(evidence.history[repo][ref])
	for _, row := range evidence.history[repo][model.IssueDeliveryKey(id)] {
		if !slices.Contains(rows, row) {
			rows = append(rows, row)
		}
	}
	return rows, nil
}
