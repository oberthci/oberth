package store

import (
	"maps"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestLiveCommitSchema33PreservesPreviousCycles(t *testing.T) {
	path, fixture := migrationFixturePath(t, 32)
	source := pool(path, "ro", testOptions(), 1)
	beforeRows := migrationPreservedRows(t, source)
	requireOK(t, source.Close())
	if len(beforeRows["agent_leases"]) != 2 {
		t.Fatal("schema 32 fixture must contain a scoped bridge and child booking")
	}

	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	requireOK(t, checkSchema(t.Context(), s.readers, Schema))
	assertMigrationPreservedRows(t, s.readers, beforeRows)
	assertMigrationRecords(t, s, fixture)
	var all, populated int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*),count(fix_sha) FROM assist_cycles`).Scan(&all, &populated))
	if all == 0 || populated != 0 {
		t.Fatal("migration invented commit-backed cycles", all, populated)
	}
	requireOK(t, s.Close())

	before := backupSourceBytes(t, path)
	previous := schemaDefinition{number: 32, baseline: baseline32}
	s, err = open(t.Context(), path, testOptions(), previous)
	if s != nil {
		requireOK(t, s.Close())
	}
	requireCode(t, err, publicerr.SchemaRefused)
	if before != backupSourceBytes(t, path) {
		t.Fatal("previous writer changed the upgraded database")
	}
}

func TestSchema29MigratesTo33(t *testing.T) {
	path, fixture := migrationFixturePath(t, 29)
	source := pool(path, "ro", testOptions(), 1)
	before := migrationPreservedRows(t, source)
	delete(before, "observations")
	tasks := observationValues(t, source)
	requireOK(t, source.Close())

	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	var version int
	requireOK(t, s.readers.QueryRowContext(t.Context(), "SELECT schema_number FROM protocol").Scan(&version))
	if version != Schema {
		t.Fatalf("upgraded protocol schema = %d, want %d", version, Schema)
	}
	requireOK(t, checkSchema(t.Context(), s.readers, Schema))
	assertMigrationPreservedRows(t, s.readers, before)
	assertMigrationRecords(t, s, fixture)
	assertMigratedRunListRef(t, s, fixture)
	assertNoObservationAccounting(t, s.readers)
	if !maps.Equal(tasks, observationValues(t, s.readers)) {
		t.Fatal("upgrade changed Task data beyond session accounting")
	}
	fresh := testStore(t)
	want, err := schemaObjects(t.Context(), fresh.readers)
	requireOK(t, err)
	got, err := schemaObjects(t.Context(), s.readers)
	requireOK(t, err)
	if got != want {
		t.Fatal("upgraded schema differs from fresh schema")
	}
}
