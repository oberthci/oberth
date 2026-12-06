package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/oberthci/oberth/internal/stateport"
)

// resolveMigrationPayloadJSON is used only while verifying/converting historical
// layouts (including unmodified old archives). Current-schema readers are strict.
func resolveMigrationPayloadJSON(ctx context.Context, tx *sql.Tx, body []byte, kind string) ([]byte, error) {
	return (payloadCodec{ctx: ctx, tx: tx, inline: func(body []byte, _ string) ([]byte, error) {
		return body, nil
	}}).json(body, kind)
}

func verifyMigrationAudit(ctx context.Context, tx *sql.Tx, domain string) (stateport.AuditHead, error) {
	return verifyAuditWith(ctx, tx, domain, resolveMigrationPayloadJSON)
}

// Schema 18 is an offline, resumable migration. Until the last transaction the
// protocol remains 17. Committed rows are self-describing and rewriting them is
// idempotent, so interruption simply restarts the bounded scan. No second layout
// or reader survives after migration. VACUUM reclaims the freed overflow pages.
func migratePayloads(ctx context.Context, db *sql.DB) error {
	for _, column := range []payloadColumn{
		{"runs", "admission", "admission"},
		{"receives", "binding", "receive"},
		{"audit", "details", "audit"},
		{"schedule_admissions", "value", "admission"},
	} {
		var after int64
		for {
			last, err := payloadBatch(ctx, db, column, after)
			if err != nil {
				return err
			}
			if last == after {
				break
			}
			after = last
		}
	}
	return vacuumPayloads(ctx, db, freeBytes)
}

// VACUUM may hold a temporary database and a rebuilt database/WAL at once.
// Estimate the compacted size from live pages, not the pre-dedup file size.
func vacuumPayloads(ctx context.Context, db *sql.DB, free func(string) (int64, error)) error {
	var pages, unused, pageSize int64
	for _, query := range []struct {
		sql   string
		value *int64
	}{
		{"PRAGMA page_count", &pages}, {"PRAGMA freelist_count", &unused}, {"PRAGMA page_size", &pageSize},
	} {
		if err := db.QueryRowContext(ctx, query.sql).Scan(query.value); err != nil {
			return databaseError(err)
		}
	}
	var seq int
	var name, path string
	if err := db.QueryRowContext(ctx, "PRAGMA database_list").Scan(&seq, &name, &path); err != nil {
		return databaseError(err)
	}
	needed := 2 * (pages - unused) * pageSize
	temporary := os.Getenv("SQLITE_TMPDIR")
	if temporary == "" {
		temporary = os.TempDir()
	}
	for _, directory := range []string{filepath.Dir(path), temporary} {
		available, err := free(directory)
		if err != nil {
			return databaseError(err)
		}
		if available < needed {
			return measuredRefusal(migrationSpace, fmt.Sprintf("VACUUM in %s: available %d bytes; required %d bytes.", directory, available, needed))
		}
	}
	if _, err := db.ExecContext(ctx, `VACUUM`); err != nil {
		return databaseError(err)
	}
	return nil
}

type payloadColumn struct{ table, column, kind string }

// At most 16 rows or 4 MiB of input per transaction (plus one oversized row).
// Close the cursor before updating to avoid a scan observing its own writes.
func payloadBatch(ctx context.Context, db *sql.DB, column payloadColumn, after int64) (int64, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return after, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	records, err := readPayloadBatch(ctx, tx, column, after)
	if err != nil {
		return after, err
	}
	if err := rewritePayloadBatch(ctx, tx, column, records); err != nil {
		return after, err
	}
	if len(records) > 0 {
		after = records[len(records)-1].id
	}
	if err := tx.Commit(); err != nil {
		return after, databaseError(err)
	}
	if _, err := db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		return after, databaseError(err)
	}
	return after, nil
}

type payloadRecord struct {
	id   int64
	body []byte
}

func readPayloadBatch(ctx context.Context, tx *sql.Tx, column payloadColumn, after int64) ([]payloadRecord, error) {
	rows, err := tx.QueryContext(ctx, `SELECT rowid,`+column.column+` FROM `+column.table+` WHERE rowid>? AND `+column.column+` IS NOT NULL ORDER BY rowid LIMIT 16`, after)
	if err != nil {
		return nil, databaseError(err)
	}
	var records []payloadRecord
	size := 0
	for rows.Next() {
		var r payloadRecord
		if err := rows.Scan(&r.id, &r.body); err != nil {
			_ = rows.Close()
			return nil, databaseError(err)
		}
		records = append(records, r)
		size += len(r.body)
		if size >= 4<<20 {
			break
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, databaseError(err)
	}
	return records, nil
}

func rewritePayloadBatch(ctx context.Context, tx *sql.Tx, column payloadColumn, records []payloadRecord) error {
	var trigger string
	if column.table == "audit" {
		if err := tx.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE name='audit_immutable'`).Scan(&trigger); err != nil {
			return databaseError(err)
		}
		if _, err := tx.ExecContext(ctx, `DROP TRIGGER audit_immutable`); err != nil {
			return databaseError(err)
		}
	}
	for _, r := range records {
		if err := rewritePayloadRow(ctx, tx, column, r); err != nil {
			return err
		}
	}
	if trigger != "" {
		if _, err := tx.ExecContext(ctx, trigger); err != nil {
			return databaseError(err)
		}
	}
	return nil
}

func rewritePayloadRow(ctx context.Context, tx *sql.Tx, column payloadColumn, r payloadRecord) error {
	original := r.body
	if column.table == "audit" {
		var err error
		original, err = resolveMigrationPayloadJSON(ctx, tx, r.body, column.kind)
		if err != nil {
			return err
		}
	}
	body, err := storePayloadJSON(ctx, tx, r.body, column.kind)
	if err != nil {
		return err
	}
	if !bytes.Equal(body, r.body) {
		if _, err := tx.ExecContext(ctx, `UPDATE `+column.table+` SET `+column.column+`=? WHERE rowid=?`, body, r.id); err != nil {
			return databaseError(err)
		}
	}
	if column.table == "audit" {
		return checkAuditPayloadRewrite(ctx, tx, payloadRecord{id: r.id, body: original})
	}
	return nil
}

func checkAuditPayloadRewrite(ctx context.Context, tx *sql.Tx, original payloadRecord) error {
	// Read back the persisted row so even an unexpected trigger rewrite cannot
	// commit bytes that break the audit chain.
	var stored []byte
	if err := tx.QueryRowContext(ctx, `SELECT details FROM audit WHERE rowid=?`, original.id).Scan(&stored); err != nil {
		return databaseError(err)
	}
	resolved, err := resolvePayloadJSON(ctx, tx, stored, "audit")
	if err != nil {
		return err
	}
	if !bytes.Equal(resolved, original.body) {
		return measuredRefusal(corrupt, "Audit payload rewrite changed the original bytes.")
	}
	return nil
}
