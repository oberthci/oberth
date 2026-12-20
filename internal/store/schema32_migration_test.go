package store

import (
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
