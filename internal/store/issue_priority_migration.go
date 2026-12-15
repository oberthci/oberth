package store

import (
	"context"
	"database/sql"
)

func migrateIssuePriority(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `ALTER TABLE issues ADD COLUMN `+issuePriorityColumn); err != nil {
		return databaseError(err)
	}
	_, err := tx.ExecContext(ctx, `UPDATE issues SET value=json_set(value,'$.priority','medium') WHERE json_valid(value)`)
	return databaseError(err)
}
