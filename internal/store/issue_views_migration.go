package store

import (
	"context"
	"database/sql"
)

const issueBacklogSchema = `
ALTER TABLE issues RENAME COLUMN priority TO old_priority;
ALTER TABLE issues ADD COLUMN priority TEXT NOT NULL DEFAULT 'medium' CHECK(priority IN ('high','medium','low','backlog'));
UPDATE issues
SET priority=old_priority,
    value=CASE WHEN json_valid(value) THEN json_remove(value,'$.work_status','$.waiting_reason','$.waiting_detail') ELSE value END;
ALTER TABLE issues DROP COLUMN old_priority;
`

func migrateIssueViews(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, issueBacklogSchema)
	return databaseError(err)
}
