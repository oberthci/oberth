package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func TestSchema9To10RootCyclesPreserveHistory(t *testing.T) {
	path, fixture := migrationFixturePath(t, 9)
	old, err := open(t.Context(), path, testOptions(), frozenSchema9())
	requireOK(t, err)
	assertMigrationRecords(t, old, fixture)
	requireOK(t, old.Close())
	s, err := open(t.Context(), path, testOptions(), frozenSchema10())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	assertMigrationRecords(t, s, fixture)
	version, _, err := s.StateMetadata(t.Context())
	requireOK(t, err)
	if version != 10 {
		t.Fatal("root migration did not advance to schema 10", version)
	}
	row := []any{fixture.Run.ID, 3, "", "root-fixer", "workflow-fixture", "node-root", "pod-root", 1, "2026-11-16T12:00:00Z", nil, "open", nil, "", "", "", "", 0, `[]`, "none"}
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO assist_cycles VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, row...)
	requireOK(t, err)
	run, err := migrationRunForTest(t.Context(), s, fixture.Run.ID)
	requireOK(t, err)
	if run.Assistance.Count != 3 {
		t.Fatal("upgraded root cycle was not counted", run.Assistance)
	}
	row[1], row[7] = 4, 2
	if _, err := s.writer.ExecContext(t.Context(), `INSERT INTO assist_cycles VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, row...); err == nil {
		t.Fatal("migration lost the one-open-cycle-per-node index")
	}
	row[0] = "missing-migration-run"
	if _, err := s.writer.ExecContext(t.Context(), `INSERT INTO assist_cycles VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, row...); err == nil {
		t.Fatal("migration lost the run foreign key")
	}
	if _, err := s.writer.ExecContext(t.Context(), `UPDATE assist_cycles SET cause='source_unavailable' WHERE run_id=? AND seq=1`, fixture.Run.ID); err == nil {
		t.Fatal("migration lost closed-cycle immutability")
	}
}

func TestSchema10RootMigrationRollback(t *testing.T) {
	path, fixture := migrationFixturePath(t, 9)
	target := currentSchema()
	step := target.migrations[9]
	target.migrations[9] = schemaMigration{baseline: step.baseline, apply: func(ctx context.Context, tx *sql.Tx) error {
		if err := step.apply(ctx, tx); err != nil {
			return err
		}
		return errors.New("root migration refused")
	}}
	if _, err := open(t.Context(), path, testOptions(), target); err == nil {
		t.Fatal("failed root migration committed")
	}
	s, err := open(t.Context(), path, testOptions(), frozenSchema9())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	requireOK(t, checkLayout(t.Context(), s.readers, baseline9))
	assertMigrationRecords(t, s, fixture)
	version, _, err := s.StateMetadata(t.Context())
	requireOK(t, err)
	if version != 9 {
		t.Fatal("rollback changed the source schema", version)
	}
}
