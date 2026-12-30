package store

import (
	"github.com/oberthci/oberth/internal/publicerr"
	"testing"
)

func TestSchema35AddsProofReadIndexesWithoutChangingRecords(t *testing.T) {
	path, fixture := migrationFixturePath(t, 34)
	source := pool(path, "ro", testOptions(), 1)
	before := migrationPreservedRows(t, source)
	requireOK(t, source.Close())
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	requireOK(t, checkSchema(t.Context(), s.readers, Schema))
	assertMigrationPreservedRows(t, s.readers, before)
	assertMigrationRecords(t, s, fixture)
	fresh := testStore(t)
	want, err := schemaObjects(t.Context(), fresh.readers)
	requireOK(t, err)
	got, err := schemaObjects(t.Context(), s.readers)
	requireOK(t, err)
	if got != want {
		t.Fatal("migration and fresh layouts differ")
	}
	requireOK(t, s.Close())
	beforeBytes := backupSourceBytes(t, path)
	old, err := open(t.Context(), path, testOptions(), schemaDefinition{number: 34, baseline: baseline34})
	if old != nil {
		requireOK(t, old.Close())
	}
	requireCode(t, err, publicerr.SchemaRefused)
	if beforeBytes != backupSourceBytes(t, path) {
		t.Fatal("previous writer changed schema 35")
	}
}
