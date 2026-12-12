package store

import (
	"context"
	"database/sql"
)

// Authored state no longer duplicates claim and delivery facts. The version,
// records advance together in the migration owner's transaction.
func migrateIssueState(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `UPDATE issues SET value=json_remove(
 CASE WHEN json_extract(value,'$.work_status') IN ('todo','active') OR (json_extract(value,'$.work_status')='waiting' AND trim(coalesce(json_extract(value,'$.waiting_reason'),''))='')
 THEN json_set(value,'$.work_status','') ELSE value END,
 '$.stale','$.stale_active') WHERE CASE WHEN json_valid(value) THEN json_extract(value,'$.work_status') IN ('todo','active') OR (json_extract(value,'$.work_status')='waiting' AND trim(coalesce(json_extract(value,'$.waiting_reason'),''))='') OR json_type(value,'$.stale') IS NOT NULL OR json_type(value,'$.stale_active') IS NOT NULL ELSE 0 END`)
	return err
}
