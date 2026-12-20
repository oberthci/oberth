package store

import (
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestAgentLeasesSchema31Upgrade(t *testing.T) {
	path, fixture := migrationFixturePath(t, 30)
	source := pool(path, "ro", testOptions(), 1)
	before := migrationPreservedRows(t, source)
	requireOK(t, source.Close())
	if len(before["payload_list_refs"]) == 0 {
		t.Fatal("schema 30 fixture lacks run-list projections")
	}
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	requireOK(t, checkSchema(t.Context(), s.readers, Schema))
	assertMigrationPreservedRows(t, s.readers, before)
	assertMigrationRecords(t, s, fixture)
	leases, err := s.LiveAgentLeases(t.Context(), s.options.Clock())
	requireOK(t, err)
	if len(leases) != 0 {
		t.Fatal("migration invented bookings", leases)
	}
}

func TestAgentLeasesPreviousSchemaRefusesBeforeChanges(t *testing.T) {
	path, _ := migrationFixturePath(t, 30)
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	requireOK(t, s.Close())
	before := backupSourceBytes(t, path)
	previous := schemaDefinition{number: 30, baseline: baseline30}
	s, err = open(t.Context(), path, testOptions(), previous)
	if s != nil {
		requireOK(t, s.Close())
	}
	requireCode(t, err, publicerr.SchemaRefused)
	if err == nil || before != backupSourceBytes(t, path) {
		t.Fatal("previous reader must refuse before changing the upgraded database", err)
	}
}
