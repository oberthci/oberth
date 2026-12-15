package store

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestOldSchemaRefusedBeforeChanges(t *testing.T) {
	for number := 6; number < 22; number++ {
		t.Run(fmt.Sprint(number), func(t *testing.T) {
			path, _ := migrationFixturePath(t, 22)
			db := pool(path, "rw", testOptions(), 1)
			var trigger, mode string
			requireOK(t, db.QueryRowContext(t.Context(), `SELECT sql FROM sqlite_master WHERE name='protocol_immutable'`).Scan(&trigger))
			execute(t, db, `DROP TRIGGER protocol_immutable`)
			_, err := db.ExecContext(t.Context(), `UPDATE protocol SET schema_number=?`, number)
			requireOK(t, err)
			execute(t, db, trigger)
			head := independentHead(t, db)
			requireOK(t, db.QueryRowContext(t.Context(), `PRAGMA journal_mode=DELETE`).Scan(&mode))
			requireOK(t, db.Close())
			before := backupSourceBytes(t, path)
			_, err = Open(t.Context(), path, testOptions())
			assertOldSchemaAdvice(t, err)
			problem := publicerr.Classify(err)
			var old *stateport.OldSchemaError
			if problem.Reason() != fmt.Sprintf("Database schema %d is too old.", number) || !errors.As(err, &old) || old.Schema != number {
				t.Fatal("database open lost its schema refusal", err)
			}
			if before != backupSourceBytes(t, path) {
				t.Fatal("refused open changed source")
			}
			for _, history := range []bool{false, true} {
				b, err := NewBackup(path)
				requireOK(t, err)
				opts := stateport.Options{WithHistory: history, Schema: number, Protocol: testOptions().Protocol}
				var snapshot bytes.Buffer
				_, err = b.Snapshot(t.Context(), opts, &snapshot)
				assertOldSchemaAdvice(t, err)
				assertOldBackupReason(t, err, number)
				if snapshot.Len() != 0 || before != backupSourceBytes(t, path) {
					t.Fatal("refused snapshot changed source or emitted output")
				}
			}
			opts := stateport.Options{WithHistory: true, Schema: number, Protocol: testOptions().Protocol}
			var archive bytes.Buffer
			requireOK(t, emitArchive(t.Context(), archiveOutput{path: path, options: opts, out: &archive, pins: []byte("archive pins"), report: stateport.BackupReport{Schema: number, AuditHead: head, Integrity: true, ForeignKeys: true}}))
			b, err := NewBackup(path)
			requireOK(t, err)
			checkOldSchemaArchives(t, b, opts, archive.Bytes())

			if before != backupSourceBytes(t, path) {
				t.Fatal("archive review changed source")
			}
		})
	}
}

func checkOldSchemaArchives(t *testing.T, b *Backup, opts stateport.Options, archive []byte) {
	t.Helper()
	for _, exact := range []bool{false, true} {
		current := opts
		if !exact {
			current.Schema = Schema
		}
		_, err := b.Inspect(t.Context(), current, bytes.NewReader(archive))
		assertOldSchemaAdvice(t, err)
		assertOldBackupReason(t, err, opts.Schema)
		_, err = b.InspectRecorded(t.Context(), current, bytes.NewReader(archive))
		assertOldSchemaAdvice(t, err)
		assertOldBackupReason(t, err, opts.Schema)
		target := t.TempDir()
		destination := filepath.Join(target, "restored.sqlite")
		pins := HostPinsPath(destination)
		requireOK(t, os.MkdirAll(filepath.Dir(pins), 0700))
		requireOK(t, os.WriteFile(pins, []byte("existing pins"), 0600))
		entries, err := os.ReadDir(target)
		requireOK(t, err)
		_, err = b.Restore(t.Context(), stateport.RestoreRequest{Options: current, Destination: destination}, bytes.NewReader(archive))
		assertOldSchemaAdvice(t, err)
		assertOldBackupReason(t, err, opts.Schema)
		after, err := os.ReadDir(target)
		requireOK(t, err)
		if !reflect.DeepEqual(entries, after) {
			t.Fatal("refused restore changed destination directory")
		}
		body, err := os.ReadFile(pins)
		requireOK(t, err)
		if string(body) != "existing pins" {
			t.Fatal("refused restore replaced pins")
		}
	}
}

func assertOldBackupReason(t *testing.T, err error, number int) {
	t.Helper()
	if publicerr.Classify(err).Reason() != fmt.Sprintf("Backup schema %d is too old.", number) {
		t.Fatal("backup lost its schema refusal", err)
	}
}

func assertOldSchemaAdvice(t *testing.T, err error) {
	t.Helper()
	requireCode(t, err, publicerr.SchemaRefused)
	problem := publicerr.Classify(err)
	if problem.Remedy() != "Restore with its release, upgrade via v0.30.58 to this one." {
		t.Fatal("old schema lost its recovery release", err)
	}
}

func TestMalformedIssueDoesNotBlockOpen(t *testing.T) {
	path, fixture := migrationFixturePath(t, 22)
	db := pool(path, "rw", testOptions(), 1)
	execute(t, db, `INSERT INTO issues(revision,upstream,repo,state,value) VALUES(1,'other','other/team/repo','open','not-json')`)
	requireOK(t, db.Close())
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	run, err := s.Run(t.Context(), fixture.Run.ID)
	requireOK(t, err)
	if run.ID != fixture.Run.ID {
		t.Fatal("malformed issue lost unrelated run")
	}
	issues, err := s.Issues(t.Context(), []string{fixture.Run.Repo}, model.IssueFilter{Limit: 100})
	requireOK(t, err)
	if len(issues) != 2 {
		t.Fatal("unrelated malformed issue broke listing", issues)
	}
}

func TestQueryIndexDefinitionStillVerified(t *testing.T) {
	for _, statement := range []string{`DROP INDEX run_history`, `DROP INDEX run_history; CREATE INDEX run_history ON runs(id)`, `CREATE INDEX issue_totals ON issues(state)`, `CREATE INDEX issue_ci ON issues(repo)`, `CREATE TABLE issue_ci(value TEXT)`} {
		t.Run(statement, func(t *testing.T) {
			path, _ := migrationFixturePath(t, 22)
			db := pool(path, "rw", testOptions(), 1)
			execute(t, db, statement)
			requireOK(t, db.Close())
			_, err := Open(t.Context(), path, testOptions())
			requireCode(t, err, publicerr.SchemaRefused)
			_, err = verifyDatabase(t.Context(), path, stateport.Options{Schema: 22, Protocol: testOptions().Protocol})
			requireCode(t, err, publicerr.SchemaRefused)
		})
	}
}
