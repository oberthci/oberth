package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func TestIssueMilestoneMigrationRollsBack(t *testing.T) {
	t.Parallel()
	path, fixture := migrationFixturePath(t, 16)
	target := currentSchema()
	step := target.migrations[16]
	target.migrations[16] = schemaMigration{baseline: step.baseline, apply: func(ctx context.Context, tx *sql.Tx) error {
		if err := step.apply(ctx, tx); err != nil {
			return err
		}
		return errors.New("injected migration failure")
	}}
	if s, err := open(t.Context(), path, testOptions(), target); err == nil {
		requireOK(t, s.Close())
		t.Fatal("failed migration committed")
	}
	db := pool(path, "ro", testOptions(), 1)
	requireOK(t, checkLayout(t.Context(), db, baseline16))
	var version int
	requireOK(t, db.QueryRowContext(t.Context(), `SELECT schema_number FROM protocol`).Scan(&version))
	requireOK(t, db.Close())
	if version != 16 {
		t.Fatal("failed migration advanced schema", version)
	}
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	assertMigrationRecords(t, s, fixture)
	var count int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM issues WHERE milestone IS NOT NULL`).Scan(&count))
	if count != 0 {
		t.Fatal("migration invented links", count)
	}
}
