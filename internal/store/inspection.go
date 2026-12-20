package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func verifyDatabase(ctx context.Context, path string, options stateport.Options) (report stateport.BackupReport, resultErr error) {
	db := pool(path, "rw", Options{BusyTimeout: 5 * time.Second}, 1)
	defer func() { resultErr = errors.Join(resultErr, db.Close()) }()
	return verifyOpenDatabase(ctx, db, options)
}

func verifyOpenDatabase(ctx context.Context, db *sql.DB, options stateport.Options) (report stateport.BackupReport, resultErr error) {
	// Verification only receives private staged copies. The embedded engine
	// skips CHECK-constraint integrity verification for read-only databases.
	if err := checkProtocol(ctx, db, options); err != nil {
		return report, err
	}
	if err := checkSchema(ctx, db, options.Schema); err != nil {
		return report, err
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return report, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	limit, _ := options.Limit()
	if _, err := databaseSize(ctx, tx, limit); err != nil {
		return report, err
	}
	if err := checkIntegrity(ctx, tx); err != nil {
		return report, err
	}
	head, err := verifySnapshotAudit(ctx, tx, options)
	if err != nil {
		return report, err
	}
	essential, err := snapshotIsEssential(ctx, tx, head, options.Schema)
	if err != nil {
		return report, err
	}
	return stateport.BackupReport{Essential: essential, Schema: options.Schema, AuditHead: head, Integrity: true, ForeignKeys: true}, ctx.Err()
}

// checkIntegrity runs SQLite's integrity and foreign-key checks. A check that
// cannot run keeps its database answer; damage SQLite reports while reading
// is still an integrity answer.
func checkIntegrity(ctx context.Context, tx *sql.Tx) error {
	var integrity string
	if err := tx.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&integrity); err != nil {
		return databaseError(err)
	}
	if integrity != "ok" {
		return refuse(corrupt, nil)
	}
	rows, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return databaseError(err)
	}
	found := rows.Next()
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return databaseError(err)
	}
	if found {
		return refuse(corrupt, nil)
	}
	return nil
}

func checkSchema(ctx context.Context, db *sql.DB, number int) error {
	layout, err := currentSchema().layout(number)
	if err != nil {
		return err
	}
	return checkLayout(ctx, db, layout)
}

type schemaReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

//nolint:gochecknoglobals // Only the compiled-in release layouts are cached.
var expectedLayouts sync.Map

func checkLayout(ctx context.Context, db schemaReader, layout string) error {
	if err := ctx.Err(); err != nil {
		return databaseError(err)
	}
	want, err := expectedLayout(ctx, layout)
	if err != nil {
		return err
	}
	got, err := schemaObjects(ctx, db)
	if err != nil {
		return err
	}
	if got != want {
		return refuse(schema, nil)
	}
	return nil
}

func expectedLayout(ctx context.Context, layout string) (string, error) {
	if cached, ok := expectedLayouts.Load(layout); ok {
		return cached.(string), nil
	}
	objects, err := buildExpectedLayout(ctx, layout)
	if err != nil {
		return "", err
	}
	expectedLayouts.Store(layout, objects)
	return objects, nil
}

func buildExpectedLayout(ctx context.Context, layout string) (_ string, resultErr error) {
	expected, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return "", databaseError(err)
	}
	expected.SetMaxOpenConns(1)
	defer func() { resultErr = errors.Join(resultErr, expected.Close()) }()
	if _, err := expected.ExecContext(ctx, layout); err != nil {
		return "", databaseError(err)
	}
	return schemaObjects(ctx, expected)
}

func schemaObjects(ctx context.Context, db schemaReader) (string, error) {
	rows, err := db.QueryContext(ctx, `SELECT type,name,tbl_name,coalesce(sql,'') FROM sqlite_master WHERE name NOT LIKE 'sqlite_%' ORDER BY type,
name`)
	if err != nil {
		return "", databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	var result strings.Builder
	for rows.Next() {
		var kind, name, table, statement string
		if err := rows.Scan(&kind, &name, &table, &statement); err != nil {
			return "", databaseError(err)
		}
		result.WriteString(encode([]string{kind, name, table, statement}))
		result.WriteByte('\n')
	}
	return result.String(), databaseError(rows.Err())
}

func verifySnapshotAudit(ctx context.Context, tx *sql.Tx, options stateport.Options) (stateport.AuditHead, error) {
	return verifyAudit(ctx, tx, options.Protocol.AuditDomain)
}

// A one-entry seam is the essential export's boundary. Once new audit actions
// follow it, a history snapshot carries that chain as ordinary retained history.
func snapshotIsEssential(ctx context.Context, tx *sql.Tx, head stateport.AuditHead, number int) (bool, error) {
	if head.ID != 1 {
		return false, nil
	}
	var action string
	if err := tx.QueryRowContext(ctx, `SELECT action FROM audit WHERE id=1`).Scan(&action); err != nil {
		return false, databaseError(err)
	}
	if action != restoreSeamAction {
		return false, nil
	}
	return verifyEssentialSnapshot(ctx, tx, number)
}
