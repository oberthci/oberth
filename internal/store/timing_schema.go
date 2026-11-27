package store

import (
	"context"
	"database/sql"
)

const nativeTimingSchema = `
CREATE TABLE native_timing(
 run_id TEXT NOT NULL REFERENCES runs(id),
 kind TEXT NOT NULL CHECK(kind IN ('workflow','step','detail')),
 path TEXT NOT NULL,
 value TEXT NOT NULL,
 PRIMARY KEY(run_id,kind,path)
) WITHOUT ROWID;
`

func addNativeTiming(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, nativeTimingSchema)
	return err
}
