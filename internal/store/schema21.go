package store

import (
	"context"
	"database/sql"
)

const receivedHeadSchema = `CREATE TABLE receive_heads(
 repo_id INTEGER NOT NULL REFERENCES repositories(id),
 ref TEXT NOT NULL,
 object_sha TEXT NOT NULL,
 heads BLOB NOT NULL,
 deleted INTEGER NOT NULL CHECK(deleted IN (0,1)),
 PRIMARY KEY(repo_id,ref)
);`

func migrateReceivedHeads(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, receivedHeadSchema); err != nil {
		return databaseError(err)
	}
	return rebuildReceivedIndex(ctx, tx)
}
