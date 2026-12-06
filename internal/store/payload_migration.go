package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"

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
func migratePayloads(ctx context.Context, db *sql.DB, protocol stateport.Protocol, target schemaDefinition) error {
	needed, err := installPayloads(ctx, db, protocol, target)
	if err != nil || !needed {
		return err
	}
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
	return finishPayloadMigration(ctx, db, protocol, target)
}

func installPayloads(ctx context.Context, db *sql.DB, protocol stateport.Protocol, target schemaDefinition) (bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	number, err := readBoundProtocol(ctx, tx, protocol)
	if err != nil {
		return false, err
	}
	if number == target.number {
		return false, checkLayout(ctx, tx, target.baseline)
	}
	if number != 17 {
		return false, refuse(schema, nil)
	}
	var installed bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name='payloads')`).Scan(&installed); err != nil {
		return false, databaseError(err)
	}
	layout := baseline17
	if installed {
		layout = target.baseline
	}
	if err := checkLayout(ctx, tx, layout); err != nil {
		return false, err
	}
	if _, err := verifyMigrationAudit(ctx, tx, protocol.AuditDomain); err != nil {
		return false, err
	}
	if !installed {
		if err := target.migrations[17].apply(ctx, tx); err != nil {
			return false, databaseError(err)
		}
	}
	if err := tx.Commit(); err != nil {
		return false, databaseError(err)
	}
	return true, nil
}

func finishPayloadMigration(ctx context.Context, db *sql.DB, protocol stateport.Protocol, target schemaDefinition) error {
	// Checkpoint between batches keeps the WAL bounded; VACUUM needs spare disk
	// for one compact database, not memory proportional to the historical rows.
	if _, err := db.ExecContext(ctx, `VACUUM`); err != nil {
		return databaseError(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := checkLayout(ctx, tx, target.baseline); err != nil {
		return err
	}
	if _, err := verifyAudit(ctx, tx, protocol.AuditDomain); err != nil {
		return err
	}
	var trigger string
	if err := tx.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE name='protocol_immutable'`).Scan(&trigger); err != nil {
		return databaseError(err)
	}
	if _, err := tx.ExecContext(ctx, `DROP TRIGGER protocol_immutable;
UPDATE protocol SET schema_number=18 WHERE singleton=1;`+trigger); err != nil {
		return databaseError(err)
	}
	return databaseError(tx.Commit())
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
