package store

import (
	"context"
	"database/sql"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

const issuePageCloserQuery = `WITH closing AS (
 SELECT value ->> '$[0]' AS position,value ->> '$[1]' AS scope,value ->> '$[2]' AS issue_id,
 value ->> '$[3]' AS at,value ->> '$[4]' AS repo,value ->> '$[5]' AS upstream,
 value ->> '$[6]' AS resource_id,value ->> '$[3]' AS audit_at FROM json_each(?)
 ) SELECT position,` + issueCloserExpression + ` FROM closing`

func needsNativeCloser(v *model.Issue) bool {
	if v.State != model.IssueClosed || v.ClosedAt == nil || v.ClosedBy != "" {
		return false
	}
	if v.Closer != "" {
		v.ClosedBy = v.Closer
		return false
	}
	return true
}

// Read one page's native attribution in its existing snapshot. Only the small
// ownership and closing-time keys enter SQLite again, never the issue bodies.
func readPageClosers(ctx context.Context, tx *sql.Tx, issues []model.Issue) error {
	keys := [][]any{}
	for i := range issues {
		v := &issues[i]
		if !needsNativeCloser(v) {
			continue
		}
		at := v.ClosedAt.UTC().Format(timestampFormat)
		scope := stateport.EventScope(model.AgentEvent{Repo: v.Repo, Upstream: v.Upstream})
		keys = append(keys, []any{i, scope, v.ID, at, v.Repo, v.Upstream, formatID(v.ID)})
	}
	if len(keys) == 0 {
		return nil
	}
	rows, err := tx.QueryContext(ctx, issuePageCloserQuery, encode(keys))
	if err != nil {
		return databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var i int
		var actor string
		if err := rows.Scan(&i, &actor); err != nil {
			return databaseError(err)
		}
		setNativeCloser(&issues[i], actor)
	}
	return databaseError(rows.Err())
}

func setNativeCloser(v *model.Issue, actor string) {
	v.ClosedBy = actor
	if v.ClosedBy == "" && v.Kind == model.IssueCI {
		v.ClosedBy = "system"
	}
}
