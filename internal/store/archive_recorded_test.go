package store

import (
	"bytes"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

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
			path, _ := migrationFixturePath(t, 6)
			options := stateport.Options{Schema: 6, Protocol: testOptions().Protocol}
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
