package store

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func frozenSchema8() schemaDefinition {
	current := currentSchema()
	return schemaDefinition{number: 8, baseline: baseline8, migrations: map[int]schemaMigration{6: current.migrations[6], 7: current.migrations[7]}}
}

func TestTimingSchema9RequiresSchema8Recovery(t *testing.T) {
	path, fixture := migrationFixturePath(t, 8)
	old, err := open(t.Context(), path, testOptions(), frozenSchema8())
	requireOK(t, err)
	options := stateport.Options{Protocol: testOptions().Protocol, Schema: 8}
	var archive bytes.Buffer
	report, err := old.Snapshot(t.Context(), options, &archive)
	requireOK(t, err)
	if report.Schema != 8 {
		t.Fatal("pre-upgrade archive lost its schema", report)
	}
	requireOK(t, old.Close())
	upgraded, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	assertMigrationRecords(t, upgraded, fixture)
	requireOK(t, upgraded.Close())
	before, err := os.ReadFile(path)
	requireOK(t, err)
	_, err = open(t.Context(), path, testOptions(), frozenSchema8())
	requireCode(t, err, publicerr.SchemaRefused)
	after, err := os.ReadFile(path)
	requireOK(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("schema-8 reader changed schema 9 on refusal")
	}
	backup, err := NewBackup(path)
	requireOK(t, err)
	destination := filepath.Join(t.TempDir(), "restored-schema8.sqlite")
	restored, err := backup.Restore(t.Context(), stateport.RestoreRequest{Options: options, Destination: destination}, bytes.NewReader(archive.Bytes()))
	requireOK(t, err)
	if restored != report {
		t.Fatal("pre-upgrade restore changed its manifest", restored, report)
	}
	recovered, err := open(t.Context(), destination, testOptions(), frozenSchema8())
	requireOK(t, err)
	assertMigrationRecords(t, recovered, fixture)
	number, _, err := recovered.StateMetadata(t.Context())
	requireOK(t, err)
	if number != 8 {
		t.Fatal("recovery silently upgraded the restored database", number)
	}
	requireOK(t, recovered.Close())
}
