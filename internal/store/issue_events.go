package store

import (
	"context"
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
	if v.Repo != "" && v.Branch != "" {
		out, err = s.issueBranchActivity(ctx, q)
		if err != nil {
			return nil, err
		}
		delivery, err := s.issueDeliveryActivity(ctx, v.Repo, v.Branch)
		if err != nil {
			return nil, err
		}
		out = append(out, delivery...)
	}
	rows, err := s.readers.QueryContext(ctx, `SELECT value FROM events WHERE repo=? AND kind='issue.updated' AND json_extract(value,'$.issue_id')=? AND coalesce(json_extract(value,'$.repo'),'')=? AND coalesce(json_extract(value,'$.upstream'),'')=? ORDER BY id DESC LIMIT 50`, stateport.EventScope(model.AgentEvent{Repo: v.Repo, Upstream: v.Upstream}), v.ID, v.Repo, v.Upstream)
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
			return nil, refuse(corrupt, err)
		}
		out = append(out, stateport.IssueEventActivity(e)...)
	}
	slices.SortStableFunc(out, func(a, b model.IssueActivity) int { return b.Time.Compare(a.Time) })
	return out[:min(50, len(out))], databaseError(rows.Err())
}

func (s *Store) issueDeliveryActivity(ctx context.Context, repo, ref string) ([]model.IssueActivity, error) {
	promotions := []model.Promotion{}
	publications := []model.Publication{}
	rows, err := s.readers.QueryContext(ctx, `SELECT value FROM promotions WHERE repo_id=(SELECT id FROM repositories WHERE canonical=?) AND status='passed'`, repo)
	if err != nil {
		return nil, databaseError(err)
	}
	for rows.Next() {
		var raw string
		var p model.Promotion
		if err = rows.Scan(&raw); err == nil {
			err = json.Unmarshal([]byte(raw), &p)
		}
		if err != nil {
			_ = rows.Close()
			return nil, databaseError(err)
		}
		promotions = append(promotions, p)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, databaseError(err)
	}
	rows, err = s.readers.QueryContext(ctx, `SELECT value FROM publications WHERE repo_id=(SELECT id FROM repositories WHERE canonical=?) AND status='delivered'`, repo)
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var raw string
		var p model.Publication
		if err = rows.Scan(&raw); err == nil {
			err = json.Unmarshal([]byte(raw), &p)
		}
		if err != nil {
			return nil, databaseError(err)
		}
		publications = append(publications, p)
	}
	return model.IssueDeliveryActivity(repo, ref, promotions, publications), databaseError(rows.Err())
}
