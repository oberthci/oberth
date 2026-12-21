package store

import (
	"archive/tar"
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestEssentialPreviousSchemaRestoresThenMigratesAtStartup(t *testing.T) {
	for _, number := range []int{22} {
		t.Run(fmt.Sprint(number), func(t *testing.T) {
			path, _ := migrationFixturePath(t, number)
			source := pool(path, "ro", testOptions(), 1)
			defer func() { requireOK(t, source.Close()) }()
			oldHead := independentHead(t, source)
			backup, err := NewBackup(path)
			requireOK(t, err)
			options := stateport.Options{Schema: number, Protocol: testOptions().Protocol}
			var archive bytes.Buffer
			report, err := backup.Snapshot(t.Context(), options, &archive)
			requireOK(t, err)
			if !report.Essential || report.Schema != number || report.AuditHead.ID != 1 {
				t.Fatal("old-schema snapshot lost its essential seam", report)
			}
			destination := filepath.Join(t.TempDir(), "restored.sqlite")
			options.Schema = Schema
			restoredReport, err := backup.Restore(t.Context(), stateport.RestoreRequest{Options: options, Destination: destination}, bytes.NewReader(archive.Bytes()))
			requireOK(t, err)
			if restoredReport != report {
				t.Fatal("restore changed the old-schema report", restoredReport, report)
			}
			assertExactEssentialRestore(t, destination, archive.Bytes(), number)
			restored, err := Open(t.Context(), destination, testOptions())
			requireOK(t, err)
			defer func() { requireOK(t, restored.Close()) }()
			requireOK(t, checkProtocol(t.Context(), restored.readers, options))
			requireOK(t, checkSchema(t.Context(), restored.readers, Schema))
			for _, name := range []string{"repositories", "issues", "authority_grants", "schedule_admissions"} {
				if !reflect.DeepEqual(expectedEssentialRows(t, source, name), backupRows(t, restored.readers, name)) {
					t.Fatalf("startup migration changed essential table %s", name)
				}
			}
			assertMigratedEssentialAudit(t, restored, report, oldHead)
			assertEmptyHistory(t, restored)
			accepted(t, restored, "after-old-essential-restore")
			verifyBackupAudit(t, restored, false)
		})
	}
}

// The frozen schema22 writer stored these two retired facts. Every other row byte stays exact.
func expectedEssentialRows(t *testing.T, source *sql.DB, name string) []string {
	t.Helper()
	// Essential archives omit runs, so step 34 fills their derived total with zero.
	if name == "repositories" {
		return backupSelectedRows(t, source, name, "id,upstream,name,canonical,archived,ssh_key_fingerprint,0")
	}
	rows := backupRows(t, source, name)
	if name == "issues" {
		for i, row := range rows {
			row = strings.ReplaceAll(row, `,\"stale\":false`, "")
			var values []any
			requireOK(t, json.Unmarshal([]byte(row), &values))
			var body string
			requireOK(t, source.QueryRowContext(t.Context(), `SELECT json_set(json_remove(?,'$.work_status','$.waiting_reason','$.waiting_detail'),'$.priority','medium')`, values[5]).Scan(&body))
			values[5] = body
			values = append(values, "medium")
			raw, err := json.Marshal(values)
			requireOK(t, err)
			rows[i] = string(raw)
		}
	}
	return rows
}

func assertMigratedEssentialAudit(t *testing.T, restored *Store, report stateport.BackupReport, oldHead stateport.AuditHead) {
	t.Helper()
	actions, head, err := restored.Audit(t.Context(), 0, 100)
	requireOK(t, err)
	if len(actions) != 1 || head != report.AuditHead {
		t.Fatal("startup migration changed the snapshot seam", actions, head)
	}
	var seam auditSeam
	requireOK(t, json.Unmarshal([]byte(actions[0].Details), &seam))
	if seam.End.Head != oldHead || seam.End.Time == "" {
		t.Fatal("startup migration lost the preceding audit endpoint", seam)
	}
}

func assertExactEssentialRestore(t *testing.T, path string, archive []byte, number int) {
	t.Helper()
	reader := tar.NewReader(bytes.NewReader(archive))
	for {
		header, err := reader.Next()
		requireOK(t, err)
		if header.Name != "oberth.sqlite" {
			continue
		}
		member, err := io.ReadAll(reader)
		requireOK(t, err)
		restored, err := os.ReadFile(path)
		requireOK(t, err)
		if !bytes.Equal(member, restored) {
			t.Fatal("restore changed the verified archive database")
		}
		break
	}
	db := pool(path, "ro", testOptions(), 1)
	defer func() { requireOK(t, db.Close()) }()
	options := stateport.Options{Schema: number, Protocol: testOptions().Protocol}
	requireOK(t, checkProtocol(t.Context(), db, options))
	requireOK(t, checkSchema(t.Context(), db, number))
}

func TestEssentialArchivesWithObservationCounts(t *testing.T) {
	for number := 26; number <= 29; number++ {
		t.Run(fmt.Sprint(number), func(t *testing.T) {
			path, _ := migrationFixturePath(t, number)
			backup, err := NewBackup(path)
			requireOK(t, err)
			options := stateport.Options{Schema: number, Protocol: testOptions().Protocol}
			var archive bytes.Buffer
			report, err := backup.Snapshot(t.Context(), options, &archive)
			requireOK(t, err)
			options.Schema = Schema
			inspected, err := backup.InspectRecorded(t.Context(), options, bytes.NewReader(archive.Bytes()))
			requireOK(t, err)
			dst := filepath.Join(t.TempDir(), "restored.sqlite")
			restored, err := backup.Restore(t.Context(), stateport.RestoreRequest{Options: options, Destination: dst}, bytes.NewReader(archive.Bytes()))
			requireOK(t, err)
			if !report.Essential || report.Schema != number || inspected != report || restored != report {
				t.Fatal("essential archive scope or identity changed", report, inspected, restored)
			}
			assertExactEssentialRestore(t, dst, archive.Bytes(), number)
		})
	}
}
