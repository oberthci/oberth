package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

const issueActivityQuery = `SELECT e.value FROM events e
 WHERE e.repo=? AND e.kind IN ('issue.updated','issue.leased','issue.released')
 AND json_extract(e.value,'$.issue_id')=?
 AND coalesce(json_extract(e.value,'$.repo'),'')=? AND coalesce(json_extract(e.value,'$.upstream'),'')=?
 AND (e.kind='issue.updated' OR EXISTS (SELECT 1 FROM json_each(e.value,'$.data') d
   WHERE json_extract(CASE WHEN d.type='object' THEN d.value END,'$.kind')='holder'))
 ORDER BY e.id DESC LIMIT ?`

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
	eventScope := stateport.EventScope(model.AgentEvent{Repo: v.Repo, Upstream: v.Upstream})
	rows, err := s.readers.QueryContext(ctx, issueActivityQuery, eventScope, v.ID, v.Repo, v.Upstream, model.IssueActivityLimit)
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

// readClosedBy derives the closer: the stored issue keeps none (Content drops it).
// Imported issues carry their source closer; a manual close is read from its
// issue.close audit row and a release close from its release event.
func readClosedBy(ctx context.Context, tx *sql.Tx, v *model.Issue) error {
	if !needsNativeCloser(v) {
		return nil
	}
	if err := readNativeCloser(ctx, tx, v); err != nil {
		return err
	}
	setNativeCloser(v, v.ClosedBy)
	return nil
}

// CloseIssue samples the clock before the writer appends its audit row. The
// newest close for this ID must be at or after the current closure, so an
// older manual close cannot fill a later automatic closure.
const issueCloserExpression = `coalesce(
 (SELECT json_extract(d.value,'$.actor') FROM events e CROSS JOIN json_each(e.value,'$.data') d
   WHERE e.repo=closing.scope AND e.kind IN ('issue.updated','issue.leased','issue.released') AND e.kind='issue.updated'
   AND json_extract(e.value,'$.issue_id')=closing.issue_id AND e.at=closing.at
   AND coalesce(json_extract(e.value,'$.repo'),'')=closing.repo AND coalesce(json_extract(e.value,'$.upstream'),'')=closing.upstream
   AND json_extract(e.value,'$.summary')='Released; issue closed' AND json_extract(d.value,'$.kind')='delivery'
   ORDER BY e.id DESC LIMIT 1),
 (SELECT actor FROM audit WHERE resource_type='issue' AND action='issue.close'
   AND resource_id=closing.resource_id AND created_at>=closing.audit_at ORDER BY id DESC LIMIT 1),'')`

const issueNativeCloserQuery = `WITH closing(scope,issue_id,at,repo,upstream,resource_id,audit_at) AS (VALUES(?,?,?,?,?,?,?))
 SELECT ` + issueCloserExpression + ` FROM closing`

func readNativeCloser(ctx context.Context, tx *sql.Tx, v *model.Issue) error {
	at := v.ClosedAt.UTC().Format(timestampFormat)
	scope := stateport.EventScope(model.AgentEvent{Repo: v.Repo, Upstream: v.Upstream})
	return databaseError(tx.QueryRowContext(ctx, issueNativeCloserQuery, scope, v.ID, at, v.Repo, v.Upstream, formatID(v.ID), at).Scan(&v.ClosedBy))
}
