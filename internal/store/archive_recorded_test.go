package store

import (
	"bytes"
	"errors"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestRecordedArchiveForeignInstallationKeepsCause(t *testing.T) {
	for _, number := range []int{22, Schema} {
		t.Run(strconv.Itoa(number), func(t *testing.T) {
			source := number
			if source == Schema {
				source = 22
			}
			path, _ := migrationFixturePath(t, source)
			if number == Schema {
				s, err := Open(t.Context(), path, testOptions())
				requireOK(t, err)
				requireOK(t, s.Close())
			}
			db := pool(path, "ro", testOptions(), 1)
			head := independentHead(t, db)
			requireOK(t, db.Close())
			options := stateport.Options{Schema: number, Protocol: testOptions().Protocol}
			var archive bytes.Buffer
			requireOK(t, emitArchive(t.Context(), archiveOutput{path: path, options: options, out: &archive,
				report: stateport.BackupReport{Schema: number, AuditHead: head, Integrity: true, ForeignKeys: true}}))
			backup, err := NewBackup(path)
			requireOK(t, err)
			for _, field := range []string{"identity", "domain"} {
				t.Run(field, func(t *testing.T) {
					foreign := options
					foreign.Schema = Schema
					if field == "identity" {
						foreign.Protocol.SchemaIdentity += "-foreign"
					} else {
						foreign.Protocol.AuditDomain += "-foreign"
					}
					_, err := backup.Restore(t.Context(), stateport.RestoreRequest{Options: foreign,
						Destination: filepath.Join(t.TempDir(), "restored.sqlite")}, bytes.NewReader(archive.Bytes()))
					requireProtocolMismatch(t, err)
					// Foreign binding takes priority even over a newer archived schema.
					foreign.Schema = 6
					_, err = backup.InspectRecorded(t.Context(), foreign, bytes.NewReader(archive.Bytes()))
					requireProtocolMismatch(t, err)
				})
			}
		})
	}
}

func requireProtocolMismatch(t *testing.T, err error) {
	t.Helper()
	requireCode(t, err, publicerr.SchemaRefused)
	var mismatch *ProtocolMismatchError
	if !errors.As(err, &mismatch) || publicerr.Classify(err).Reason() != "Database belongs to another installation." {
		t.Fatal("foreign archive lost installation refusal or recovery cause", err)
	}
}

func TestRecordedArchiveInspectionHonorsSchemaBound(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	options := backupOptions(s)
	var archive bytes.Buffer
	report, err := s.Snapshot(t.Context(), options, &archive)
	requireOK(t, err)
	backup := backupForTest(t, s)
	got, err := backup.InspectRecorded(t.Context(), options, bytes.NewReader(archive.Bytes()))
	requireOK(t, err)
	if got != report {
		t.Fatal("inspection changed supported archive evidence", got, report)
	}
	options.Schema = 6
	_, err = backup.InspectRecorded(t.Context(), options, bytes.NewReader(archive.Bytes()))
	requireCode(t, err, publicerr.SchemaRefused)
}

func TestRecordedArchiveInspectionRefusesUnsupportedSources(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"unknown", "newer", "mismatched", "extra", "foreign", "audit"} {
		t.Run(change, func(t *testing.T) {
			path, _ := migrationFixturePath(t, 22)
			options := stateport.Options{Schema: 22, Protocol: testOptions().Protocol}
			db := pool(path, "rw", testOptions(), 1)
			head := independentHead(t, db)
			switch change {
			case "unknown":
				options.Schema = 5
			case "newer":
				options.Schema = Schema + 1
			case "mismatched":
				options.Schema = Schema
			case "extra":
				execute(t, db, `CREATE TABLE unexpected(value TEXT)`)
			case "foreign":
				options.Protocol.AuditDomain += "-foreign"
			case "audit":
				execute(t, db, `UPDATE audit_head SET hash='corrupt'`)
			}
			requireOK(t, db.Close())
			var archive bytes.Buffer
			requireOK(t, emitArchive(t.Context(), archiveOutput{path: path, options: options, out: &archive,
				report: stateport.BackupReport{Schema: options.Schema, AuditHead: head, Integrity: true, ForeignKeys: true}}))
			backup, err := NewBackup(path)
			requireOK(t, err)
			if _, err := backup.InspectRecorded(t.Context(), stateport.Options{Schema: Schema, Protocol: testOptions().Protocol}, &archive); err == nil {
				t.Fatal("recorded-layout inspection accepted invalid archive", change)
			}
		})
	}
}
