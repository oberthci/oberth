package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func TestSchema21To22HoldCandidateIndexAndRollback(t *testing.T) {
	path, fixture := migrationFixturePath(t, 21)
	target := currentSchema()
	step, ok := target.migrations[21]
	if !ok {
		t.Fatal("hold candidate index needs a schema-21 migration")
	}
	previous := currentSchema()
	previous.number, previous.baseline = 21, step.baseline
	delete(previous.migrations, 21)
	target.migrations[21] = schemaMigration{baseline: step.baseline, apply: func(ctx context.Context, tx *sql.Tx) error {
		if err := step.apply(ctx, tx); err != nil {
			return err
		}
		return errors.New("hold candidate index migration interrupted")
	}}
	if _, err := open(t.Context(), path, testOptions(), target); err == nil {
		t.Fatal("interrupted index migration committed")
	}
	s, err := open(t.Context(), path, testOptions(), previous)
	requireOK(t, err)
	assertMigrationRecords(t, s, fixture)
	requireOK(t, checkLayout(t.Context(), s.readers, previous.baseline))
	requireOK(t, s.Close())
	s, err = Open(t.Context(), path, testOptions())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	assertMigrationRecords(t, s, fixture)
	var indexes int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM sqlite_master WHERE type='index' AND name='run_hold_candidates'`).Scan(&indexes))
	if indexes != 1 {
		t.Fatal("upgrade did not install the hold candidate index")
	}
}
