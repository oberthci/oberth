package store

import (
	"context"
	"database/sql"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// Frozen 802aae8f closer read; list and detail must keep these answers.
func frozenReadClosedBy2658(ctx context.Context, tx *sql.Tx, v *model.Issue) error {
	if v.State != model.IssueClosed || v.ClosedAt == nil || v.ClosedBy != "" {
		return nil
	}
	if v.Closer != "" {
		v.ClosedBy = v.Closer
		return nil
	}
	if err := frozenReadNativeCloser2658(ctx, tx, v); err != nil {
		return err
	}
	if v.ClosedBy == "" && v.Kind == model.IssueCI {
		v.ClosedBy = "system"
	}
	return nil
}

const frozenNativeCloserQuery2658 = `SELECT coalesce(
 (SELECT json_extract(d.value,'$.actor') FROM events e CROSS JOIN json_each(e.value,'$.data') d
   WHERE e.repo=? AND e.kind IN ('issue.updated','issue.leased','issue.released') AND e.kind='issue.updated'
   AND json_extract(e.value,'$.issue_id')=? AND e.at=?
   AND coalesce(json_extract(e.value,'$.repo'),'')=? AND coalesce(json_extract(e.value,'$.upstream'),'')=?
   AND json_extract(e.value,'$.summary')='Released; issue closed' AND json_extract(d.value,'$.kind')='delivery'
   ORDER BY e.id DESC LIMIT 1),
 (SELECT actor FROM audit WHERE resource_type='issue' AND action='issue.close'
   AND resource_id=? AND created_at=? ORDER BY id DESC LIMIT 1),'')`

func frozenReadNativeCloser2658(ctx context.Context, tx *sql.Tx, v *model.Issue) error {
	at := v.ClosedAt.UTC().Format(timestampFormat)
	scope := stateport.EventScope(model.AgentEvent{Repo: v.Repo, Upstream: v.Upstream})
	return databaseError(tx.QueryRowContext(ctx, frozenNativeCloserQuery2658, scope, v.ID, at, v.Repo, v.Upstream, formatID(v.ID), at).Scan(&v.ClosedBy))
}
