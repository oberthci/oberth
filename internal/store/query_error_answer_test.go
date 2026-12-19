package store

import (
	"bytes"
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func requireIntegrityAnswer(t *testing.T, name string, err error) {
	t.Helper()
	if p := publicerr.Classify(err); err == nil || p.Code() != publicerr.SchemaRefused || p.Reason() != "database integrity verification failed" {
		t.Fatalf("%s: got %v, want the integrity answer", name, err)
	}
}

func requireUnavailableAnswer(t *testing.T, name string, err error) {
	t.Helper()
	if p := publicerr.Classify(err); err == nil || p.Code() != publicerr.Unavailable {
		t.Fatalf("%s: got %v, want unavailable", name, err)
	}
}

// A read that fails, such as a cancelled one, is no evidence of damage. A
// missing row that the audit chain or a digest reference needs still is.
func TestQueryErrorsAnswerUnavailableAndDamageStaysIntegrity(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	for _, name := range []string{"origin", "second"} {
		requireOK(t, s.RegisterUpstream(t.Context(), stateport.Action{Actor: "operator"}, stateport.Upstream{Name: name, Org: name, Kind: "git", BaseURL: "https://oberth.ci", KeyName: "source"}))
	}
	domain := s.options.Protocol.AuditDomain
	live := t.Context()
	cancelled, cancel := context.WithCancel(live)
	cancel()
	read := func(t *testing.T, check func(*sql.Tx)) {
		t.Helper()
		tx, err := s.auditReaders.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
		requireOK(t, err)
		defer func() { requireOK(t, tx.Rollback()) }()
		check(tx)
	}
	read(t, func(tx *sql.Tx) {
		_, err := verifyAudit(cancelled, tx, domain)
		requireUnavailableAnswer(t, "audit query", err)
		_, err = verifyAuditWith(live, tx, domain, func(context.Context, *sql.Tx, []byte, string) ([]byte, error) {
			return nil, refuse(unavailable, nil)
		})
		requireUnavailableAnswer(t, "audit row read", err)
	})
	read(t, func(tx *sql.Tx) {
		// The read stops after the first row: the rows or the head query fails.
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		_, err := verifyAuditWith(ctx, tx, domain, func(_ context.Context, _ *sql.Tx, body []byte, _ string) ([]byte, error) {
			stop()
			return body, nil
		})
		requireUnavailableAnswer(t, "audit rows", err)
	})
	read(t, func(tx *sql.Tx) {
		requireUnavailableAnswer(t, "audit link", s.checkAuditLink(cancelled, tx, stateport.AuditRecord{AuditAction: model.AuditAction{ID: 2}}))
		requireIntegrityAnswer(t, "missing predecessor", s.checkAuditLink(live, tx, stateport.AuditRecord{AuditAction: model.AuditAction{ID: 1000}}))
	})
	read(t, func(tx *sql.Tx) {
		_, err := payloadCodec{ctx: cancelled, tx: tx, values: map[string][]byte{}}.resolve(hashBytes([]byte(`{}`)))
		requireUnavailableAnswer(t, "payload", err)
		_, err = payloadCodec{ctx: live, tx: tx, values: map[string][]byte{}}.resolve(hashBytes([]byte(`"absent"`)))
		requireIntegrityAnswer(t, "missing payload", err)
	})
	read(t, func(tx *sql.Tx) {
		requireUnavailableAnswer(t, "integrity checks", checkIntegrity(cancelled, tx))
		requireOK(t, checkIntegrity(live, tx))
	})
	// A foreign key without its row is damage SQLite reports.
	conn, err := s.writer.Conn(t.Context())
	requireOK(t, err)
	for _, statement := range []string{`PRAGMA foreign_keys=OFF`, `INSERT INTO native_steps VALUES('no-such-run','[]')`, `PRAGMA foreign_keys=ON`} {
		_, err := conn.ExecContext(t.Context(), statement)
		requireOK(t, err)
	}
	requireOK(t, conn.Close())
	read(t, func(tx *sql.Tx) {
		requireIntegrityAnswer(t, "foreign key", checkIntegrity(t.Context(), tx))
	})
}

func TestForeignKeyCheckQueryFailureIsUnavailable(t *testing.T) {
	s := testStore(t)
	// A non-unique parent key lets integrity_check pass but prevents
	// foreign_key_check from running, even on an empty child table.
	execute(t, s.writer, `CREATE TABLE bad_reference(id INTEGER REFERENCES issues(upstream))`)
	tx, err := s.readers.BeginTx(t.Context(), nil)
	requireOK(t, err)
	defer func() { requireOK(t, tx.Rollback()) }()
	var result string
	requireOK(t, tx.QueryRowContext(t.Context(), `PRAGMA integrity_check`).Scan(&result))
	if result != "ok" {
		t.Fatal(result)
	}
	requireUnavailableAnswer(t, "foreign key query", checkIntegrity(t.Context(), tx))
}

func TestMissingAuditHeadIsDamage(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	execute(t, s.writer, `DELETE FROM audit_head`)
	_, _, err := s.Audit(t.Context(), 0, 100)
	requireIntegrityAnswer(t, "audit page", err)
	tx, err := s.auditReaders.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	requireOK(t, err)
	defer func() { requireOK(t, tx.Rollback()) }()
	_, err = verifyAudit(t.Context(), tx, s.options.Protocol.AuditDomain)
	requireIntegrityAnswer(t, "audit verification", err)
}

// Every release writes audit times in one format, and the chain digest binds
// them: an unparsable time is an edit, in the live store and in an archive.
func TestEditedAuditTimestampIsDamage(t *testing.T) {
	t.Parallel()
	path, _ := migrationFixturePath(t, 22)
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	requireOK(t, s.Close())
	db := pool(path, "rw", testOptions(), 1)
	var trigger string
	requireOK(t, db.QueryRowContext(t.Context(), `SELECT sql FROM sqlite_master WHERE name='audit_immutable'`).Scan(&trigger))
	for _, statement := range []string{`DROP TRIGGER audit_immutable`, `UPDATE audit SET created_at='16 Nov 2026' WHERE id=1`, trigger} {
		execute(t, db, statement)
	}
	head := independentHead(t, db)
	requireOK(t, db.Close())
	options := stateport.Options{Schema: Schema, Protocol: testOptions().Protocol}
	var archive bytes.Buffer
	requireOK(t, emitArchive(t.Context(), archiveOutput{path: path, options: options, out: &archive,
		report: stateport.BackupReport{Schema: Schema, AuditHead: head, Integrity: true, ForeignKeys: true}}))
	backup, err := NewBackup(path)
	requireOK(t, err)
	_, err = backup.InspectRecorded(t.Context(), options, bytes.NewReader(archive.Bytes()))
	requireIntegrityAnswer(t, "archive inspection", err)
	_, err = backup.Restore(t.Context(), stateport.RestoreRequest{Options: options, Destination: filepath.Join(t.TempDir(), "restored.sqlite")}, bytes.NewReader(archive.Bytes()))
	requireIntegrityAnswer(t, "archive restore", err)
	s, err = Open(t.Context(), path, testOptions())
	if err == nil {
		defer func() { requireOK(t, s.Close()) }()
		_, _, err = s.Audit(t.Context(), 0, 100)
	}
	requireIntegrityAnswer(t, "live audit", err)
}
