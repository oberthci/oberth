package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

// assertNoObservationAccounting checks that no per-owner Task count remains.
func assertNoObservationAccounting(t *testing.T, db *sql.DB) {
	t.Helper()
	var objects int
	requireOK(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM sqlite_master WHERE name IN
 ('observation_owners','observation_owner_expiry','observation_working_expiry','observation_insert','observation_delete','observation_owner_update')`).Scan(&objects))
	if objects != 0 {
		t.Fatal("observation accounting objects remain", objects)
	}
	var sessions int
	requireOK(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM observations WHERE json_type(value,'$.Session') IS NOT NULL`).Scan(&sessions))
	if sessions != 0 {
		t.Fatal("observation session references remain", sessions)
	}
}

func observationValues(t *testing.T, db *sql.DB) map[string]string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT id,json_remove(value,'$.Session') FROM observations`)
	requireOK(t, err)
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, value string
		requireOK(t, rows.Scan(&id, &value))
		out[id] = value
	}
	requireOK(t, rows.Err())
	return out
}

func TestObservationAccountingRemovalSchema30Upgrade(t *testing.T) {
	fresh := testStore(t)
	assertNoObservationAccounting(t, fresh.readers)
	path, fixture := migrationFixturePath(t, 29)
	source := pool(path, "ro", testOptions(), 1)
	var watches int
	requireOK(t, source.QueryRowContext(t.Context(), `SELECT count(*) FROM observations WHERE json_extract(value,'$.Session') IS NOT NULL`).Scan(&watches))
	if watches != 1 {
		t.Fatal("schema 29 fixture lacks an owned watch Task with a session", watches)
	}
	var owners, retained int
	requireOK(t, source.QueryRowContext(t.Context(), `SELECT count(*),sum(retained) FROM observation_owners`).Scan(&owners, &retained))
	if owners != 2 || retained != 4 {
		t.Fatal("schema 29 fixture lacks per-owner counts", owners, retained)
	}
	before := observationValues(t, source)
	requireOK(t, source.Close())
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	requireOK(t, checkSchema(t.Context(), s.readers, Schema))
	requireOK(t, checkLayout(t.Context(), s.readers, baseline))
	assertNoObservationAccounting(t, s.readers)
	assertMigrationRecords(t, s, fixture)
	after := observationValues(t, s.readers)
	if len(after) != 4 || len(before) != len(after) {
		t.Fatal("migration changed retained Tasks", before, after)
	}
	for id, value := range before {
		if after[id] != value {
			t.Fatal("migration changed a Task beyond its session reference", id)
		}
	}
	// Admission counts the owner's live Tasks directly after the upgrade.
	s.options.RetainedObservationsPerIdentity = new(4)
	requireOK(t, s.InsertObservation(t.Context(), budgetObservation(s, "migration-owner", 0)))
	requireObservationRefusal(t, s.InsertObservation(t.Context(), budgetObservation(s, "migration-owner", 1)), "Observation retention limit reached.")
	requireOK(t, s.InsertObservation(t.Context(), budgetObservation(s, "other-owner", 0)))
	requireOK(t, s.Close())
	s, err = Open(t.Context(), path, testOptions())
	requireOK(t, err)
	assertMigrationRecords(t, s, fixture)
	assertNoObservationAccounting(t, s.readers)
}

func TestObservationAccountingRemovalSchema30Rollback(t *testing.T) {
	path, fixture := migrationFixturePath(t, 29)
	target := currentSchema()
	step := target.migrations[29]
	target.migrations[29] = schemaMigration{baseline: step.baseline, apply: func(ctx context.Context, tx *sql.Tx) error {
		if err := step.apply(ctx, tx); err != nil {
			return err
		}
		return errors.New("injected accounting removal failure")
	}}
	if s, err := open(t.Context(), path, testOptions(), target); err == nil {
		requireOK(t, s.Close())
		t.Fatal("failed accounting removal committed")
	}
	// The previous writer still opens its own layout with counts and sessions intact.
	s, err := open(t.Context(), path, testOptions(), schemaDefinition{number: 29, baseline: baseline29})
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	assertMigrationRecords(t, s, fixture)
	var owners, retained, sessions int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*),sum(retained) FROM observation_owners`).Scan(&owners, &retained))
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM observations WHERE json_extract(value,'$.Session') IS NOT NULL`).Scan(&sessions))
	if owners != 2 || retained != 4 || sessions != 1 {
		t.Fatal("rolled back removal changed schema 29 data", owners, retained, sessions)
	}
	var schema int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT schema_number FROM protocol`).Scan(&schema))
	if schema != 29 {
		t.Fatal("failed removal advanced schema", schema)
	}
}
