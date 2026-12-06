package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func frozenSchema8() schemaDefinition {
	return schemaDefinition{number: 8, baseline: baseline8, migrations: map[int]schemaMigration{6: currentSchema().migrations[6], 7: currentSchema().migrations[7]}}
}

func frozenSchema9() schemaDefinition {
	current := currentSchema()
	return schemaDefinition{number: 9, baseline: baseline9, migrations: map[int]schemaMigration{6: current.migrations[6], 7: current.migrations[7], 8: current.migrations[8]}}
}

func TestSchema8To9AssistPreservesHistory(t *testing.T) {
	path, fixture := migrationFixturePath(t, 8)
	s, err := open(t.Context(), path, testOptions(), frozenSchema9())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	assertMigrationRecords(t, s, fixture)
	version, _, err := s.StateMetadata(t.Context())
	requireOK(t, err)
	if version != 9 {
		t.Fatal("assist migration did not advance to schema 9", version)
	}
	r, err := migrationRunForTest(t.Context(), s, fixture.Run.ID)
	requireOK(t, err)
	var count, columns int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM assist_cycles`).Scan(&count))
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM pragma_table_info('runs') WHERE name LIKE 'assist_%'`).Scan(&columns))
	if count != 0 || r.Assistance.Count != 0 || columns != 0 {
		t.Fatal("migration invented cycles or added run-level assistance columns", count, r.Assistance, columns)
	}
	if !r.Origin.Assisted {
		t.Fatal("zero cycles cleared the stored evidence exclusion")
	}
}

func TestSchema9AssistMigrationRollback(t *testing.T) {
	path, fixture := migrationFixturePath(t, 8)
	target := currentSchema()
	step := target.migrations[8]
	target.migrations[8] = schemaMigration{baseline: step.baseline, apply: func(ctx context.Context, tx *sql.Tx) error {
		if err := step.apply(ctx, tx); err != nil {
			return err
		}
		return errors.New("assist migration refused")
	}}
	if _, err := open(t.Context(), path, testOptions(), target); err == nil {
		t.Fatal("failed migration committed")
	}
	s, err := open(t.Context(), path, testOptions(), frozenSchema8())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	requireOK(t, checkLayout(t.Context(), s.readers, baseline8))
	var origin string
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT origin FROM runs WHERE id=?`, fixture.Run.ID).Scan(&origin))
	if origin != encode(fixture.Run.Origin) {
		t.Fatal("migration rollback changed the prior origin")
	}
}
