package store

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestPreviousSchemaBackupRoundTripNeverMigrates(t *testing.T) {
	t.Parallel()
	for number := 22; number <= Schema; number++ {
		t.Run(fmt.Sprint(number), func(t *testing.T) {
			path, fixture := migrationFixturePath(t, min(number, Schema-1))
			if number == Schema {
				s, err := Open(t.Context(), path, testOptions())
				requireOK(t, err)
				requireOK(t, s.Close())
			}
			before := backupSourceBytes(t, path)
			layout, err := currentSchema().layout(number)
			requireOK(t, err)
			options := stateport.Options{WithHistory: true, Schema: number, Protocol: testOptions().Protocol}
			backup, err := NewBackup(path)
			requireOK(t, err)
			var archive bytes.Buffer
			report, err := backup.Snapshot(t.Context(), options, &archive)
			requireOK(t, err)
			inspected, err := backup.Inspect(t.Context(), options, bytes.NewReader(archive.Bytes()))
			requireOK(t, err)
			destination := path + ".restored"
			recorded, err := backup.InspectRecorded(t.Context(), stateport.Options{WithHistory: true, Schema: Schema, Protocol: testOptions().Protocol}, bytes.NewReader(archive.Bytes()))
			requireOK(t, err)
			if recorded != report {
				t.Fatal("recorded archive inspection changed schema or audit identity", recorded, report)
			}
			restored, err := backup.Restore(t.Context(), stateport.RestoreRequest{Options: options, Destination: destination}, bytes.NewReader(archive.Bytes()))
			requireOK(t, err)
			if report != inspected || report != restored || report.Schema != number {
				t.Fatal("backup changed schema or audit identity", report, inspected, restored)
			}
			for _, name := range []string{path, destination} {
				db := pool(name, "ro", testOptions(), 1)
				requireOK(t, checkProtocol(t.Context(), db, options))
				requireOK(t, checkLayout(t.Context(), db, layout))
				requireOK(t, db.Close())
			}
			if before != backupSourceBytes(t, path) {
				t.Fatal("backup changed the source fixture bytes")
			}
			s, err := Open(t.Context(), destination, testOptions())
			requireOK(t, err)
			assertMigrationRecords(t, s, fixture)
			requireOK(t, s.Close())
		})
	}
}

func backupSourceBytes(t *testing.T, path string) [2][32]byte {
	t.Helper()
	var state [2][32]byte
	for i, name := range []string{path, path + "-wal"} {
		body, err := os.ReadFile(name)
		if i == 0 || !os.IsNotExist(err) {
			requireOK(t, err)
		}
		state[i] = sha256.Sum256(body)
	}
	return state
}

// A previous server emits schema 22. The new CLI must inspect its exact layout
// before the installer may rotate authority or apply the new release.
func TestPreviousServerArchiveInspection(t *testing.T) {
	t.Parallel()
	path, _ := migrationFixturePath(t, 22)
	options := stateport.Options{WithHistory: true, Schema: 22, Protocol: testOptions().Protocol}
	db := pool(path, "ro", testOptions(), 1)
	tx, err := db.BeginTx(t.Context(), nil)
	requireOK(t, err)
	head, err := verifyAudit(t.Context(), tx, options.Protocol.AuditDomain)
	requireOK(t, err)
	requireOK(t, tx.Rollback())
	requireOK(t, db.Close())
	report := stateport.BackupReport{Schema: 22, AuditHead: head, Integrity: true, ForeignKeys: true}
	var archive bytes.Buffer
	requireOK(t, emitArchive(t.Context(), archiveOutput{path: path, options: options, report: report, out: &archive}))
	backup, err := NewBackup(path)
	requireOK(t, err)
	legacy := alteredArchive(t, archive.Bytes(), func(h *tar.Header, body []byte) []byte {
		if h.Name != "manifest.json" {
			return body
		}
		var fields map[string]any
		requireOK(t, json.Unmarshal(body, &fields))
		delete(fields, "essential")
		delete(fields, "previous_audit")
		body, err := json.Marshal(fields)
		requireOK(t, err)
		return body
	})
	got, err := backup.Inspect(t.Context(), options, bytes.NewReader(legacy))
	requireOK(t, err)
	if got != report {
		t.Fatal("inspection changed previous-server evidence", got)
	}
}

func TestBackupRefusesUnsupportedNumberAndLayout(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"unknown", "newer", "extra", "missing", "wrong-version", "foreign", "audit"} {
		t.Run(change, func(t *testing.T) {
			path, _ := migrationFixturePath(t, 22)
			options := stateport.Options{WithHistory: true, Schema: 22, Protocol: testOptions().Protocol}
			db := pool(path, "rw", testOptions(), 1)
			head := independentHead(t, db)
			switch change {
			case "unknown", "newer":
				options.Schema = 5
				if change == "newer" {
					options.Schema = Schema + 1
				}
				var trigger string
				requireOK(t, db.QueryRowContext(t.Context(), `SELECT sql FROM sqlite_master WHERE name='protocol_immutable'`).Scan(&trigger))
				execute(t, db, `DROP TRIGGER protocol_immutable`)
				_, err := db.ExecContext(t.Context(), `UPDATE protocol SET schema_number=?`, options.Schema)
				requireOK(t, err)
				execute(t, db, trigger)
			case "extra":
				execute(t, db, `CREATE TABLE unexpected(value TEXT)`)
			case "missing":
				execute(t, db, `DROP INDEX run_history`)
			case "wrong-version":
				options.Schema = Schema
			case "foreign":
				options.Protocol.AuditDomain += "-foreign"
			case "audit":
				execute(t, db, `UPDATE audit_head SET hash='corrupt'`)
			}
			requireOK(t, db.Close())
			backup, err := NewBackup(path)
			requireOK(t, err)
			var archive bytes.Buffer
			_, err = backup.Snapshot(t.Context(), options, &archive)
			if err == nil || archive.Len() != 0 {
				t.Fatal("unsupported backup emitted an archive", change, err)
			}
			if change != "audit" {
				requireCode(t, err, publicerr.SchemaRefused)
			}
			assertUnsupportedArchiveRefused(t, backup, archiveOutput{path: path, options: options,
				report: stateport.BackupReport{Schema: options.Schema, AuditHead: head, Integrity: true, ForeignKeys: true}})
		})
	}
}

func assertUnsupportedArchiveRefused(t *testing.T, backup *Backup, output archiveOutput) {
	t.Helper()
	var archive bytes.Buffer
	output.out = &archive
	requireOK(t, emitArchive(t.Context(), output))
	if _, err := backup.Inspect(t.Context(), output.options, bytes.NewReader(archive.Bytes())); err == nil {
		t.Fatal("inspection accepted an unsupported database")
	}
	destination := output.path + ".refused"
	if _, err := backup.Restore(t.Context(), stateport.RestoreRequest{Options: output.options, Destination: destination}, bytes.NewReader(archive.Bytes())); err == nil {
		t.Fatal("restore accepted an unsupported database")
	}
	if _, err := os.Stat(destination); !os.IsNotExist(err) {
		t.Fatal("refused restore published a database", err)
	}
}

func TestFullBackupOmitsScopeFields(t *testing.T) {
	s := essentialFixture(t)
	options := backupOptions(s)
	var archive bytes.Buffer
	_, err := s.Snapshot(t.Context(), options, &archive)
	requireOK(t, err)
	_ = alteredArchive(t, archive.Bytes(), func(h *tar.Header, body []byte) []byte {
		if h.Name == "manifest.json" {
			var fields map[string]any
			requireOK(t, json.Unmarshal(body, &fields))
			for _, name := range []string{"essential", "previous_audit"} {
				if _, ok := fields[name]; ok {
					t.Fatal("full archive adds scope field", name)
				}
			}
		}
		return body
	})
	options.WithHistory = false
	body, err := json.Marshal(options)
	requireOK(t, err)
	if bytes.Contains(body, []byte("with_history")) {
		t.Fatal("default signed options add a scope field", string(body))
	}
}
