package store

import (
	"maps"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestAgentTokensSchema32Upgrade(t *testing.T) {
	path, fixture := migrationFixturePath(t, 31)
	source := pool(path, "ro", testOptions(), 1)
	beforeRows := migrationPreservedRows(t, source)
	delete(beforeRows, "agent_leases")
	var old int
	requireOK(t, source.QueryRowContext(t.Context(), `SELECT count(*) FROM agent_leases`).Scan(&old))
	requireOK(t, source.Close())
	if old != 1 {
		t.Fatal("fixture must contain an S1 booking")
	}
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	requireOK(t, checkSchema(t.Context(), s.readers, Schema))
	assertMigrationPreservedRows(t, s.readers, beforeRows)
	assertMigrationRecords(t, s, fixture)
	leases, err := s.LiveAgentLeases(t.Context(), s.options.Clock())
	requireOK(t, err)
	if len(leases) != 0 {
		t.Fatal("migration retained a booking without a token")
	}
	requireOK(t, s.Close())
	before := backupSourceBytes(t, path)
	previous := schemaDefinition{number: 31, baseline: baseline31}
	s, err = open(t.Context(), path, testOptions(), previous)
	if s != nil {
		requireOK(t, s.Close())
	}
	requireCode(t, err, publicerr.SchemaRefused)
	if before != backupSourceBytes(t, path) {
		t.Fatal("previous writer changed the upgraded database")
	}
}

func TestSchema29MigratesTo32(t *testing.T) {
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
	if version != 32 {
		t.Fatalf("upgraded protocol schema = %d, want 32", version)
	}
	requireOK(t, checkSchema(t.Context(), s.readers, 32))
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
