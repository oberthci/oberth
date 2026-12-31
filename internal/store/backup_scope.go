package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/stateport"
)

// Every database table has one backup classification. Essential state survives
// without run history; shared payloads follow their essential schedule owners.
// sqlite_sequence preserves all identities, including omitted history owners.
func backupTables(number int) map[string]bool {
	tables := map[string]bool{
		"protocol":            true,  // Essential: server schema and identity.
		"upstreams":           true,  // Essential: forge registrations.
		"repositories":        true,  // Essential: repository registrations.
		"issue_sessions":      true,  // Essential: bridge generations, including ended sessions.
		"agent_leases":        false, // Transient: live bridge bookings.
		"issue_leases":        true,  // Essential: current and last issue workers.
		"issue_milestones":    true,  // Essential: milestone membership.
		"issues":              true,  // Essential: issues, history and comments.
		"keys":                true,  // Essential: accounts and SSH identities.
		"credentials":         true,  // Essential: authenticated sessions.
		"pins":                true,  // Essential: certificate identities.
		"certificate_records": true,  // Essential: certificate renewal terms.
		"install_admin":       true,  // Essential: installation administrator.
		"invitations":         true,  // Essential: pending account enrollment.
		"secret_grants":       true,  // Essential: secret access policy.
		"capabilities":        true,  // Essential: repository permissions.
		"authority_revision":  true,  // Essential: authority version.
		"authority_grants":    true,  // Essential: delegated access.
		"schedule_pauses":     true,  // Essential: schedule controls.
		"schedule_admissions": true,  // Essential: admitted schedule definitions.
		"pvc_owners":          true,  // Essential: persistent volume ownership.
		"audit_head":          true,  // Essential: new chain head; reset on export.
		"sqlite_sequence":     true,  // Essential: retained identity counters.
		"audit":               false, // History: old chain, including run audit.
		"runs":                false, // History: run records and admissions.
		"receive_heads":       false, // History: indexed receive state, retained with receipts.
		"receives":            false, // History: source receive bindings.
		"receive_runs":        false, // History: receive/run links.
		"obligations":         false, // History: pending run work.
		"nodes":               false, // History: run node evidence.
		"native_steps":        false, // History: run step evidence.
		"native_timing":       false, // History: native run timing.
		"publications":        false, // History: run delivery state.
		"promotions":          false, // History: run promotion state.
		"child_proofs":        false, // History: child run authorization.
		"events":              false, // History: event stream.
		"event_pruned":        false, // History: event pruning cursors.
		"ci_projection":       false, // History: latest run projections.
		"issue_work_receipts": false, // History: issue/run work receipts.
		"purge":               false, // History: run log removal receipts.
		"observations":        false, // History: transient observation tasks.
		"assist_cycles":       false, // History: run assistance cycles.
		"payloads":            true,  // Essential: schedule blobs; omit history-only.
		"payload_list_refs":   true,  // Essential: rebuilt as retained payloads are copied.
	}
	// Frozen schemas 26 to 29 include the derived counts even in an empty archive.
	if number >= 26 && number <= 29 {
		tables["observation_owners"] = false
	}
	if number >= 34 {
		tables["run_issue_mentions"] = false // History: accepted commit links.
	}
	if number >= 36 {
		tables["commit_pushers"] = true // Essential: verification authority survives with issues.
		tables["reviews"] = false       // History follows promotion receipts.
	}
	return tables
}

type essentialSnapshot struct {
	source, path string
	options      stateport.Options
	config       snapshotConfig
}

// Copy retained tables from a pinned read transaction, without history pages.
func (b essentialSnapshot) write(ctx context.Context) (resultErr error) {
	info, err := os.Lstat(b.source)
	if err != nil {
		return databaseError(err)
	}
	if !info.Mode().IsRegular() {
		return refuse(invalid, nil)
	}
	src := pool(b.source, "ro", Options{}, 1)
	defer func() { resultErr = errors.Join(resultErr, src.Close()) }()
	tx, err := src.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	end, err := essentialAuditEnd(ctx, tx, b.options)
	if err != nil {
		return err
	}
	dst, err := createBackupTarget(b.path)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, dst.Close()) }()
	target, err := dst.BeginTx(ctx, nil)
	if err != nil {
		return databaseError(err)
	}
	defer func() { _ = target.Rollback() }()
	tables := tableBackup{source: tx, target: target, path: b.path, config: b.config}
	if err := tables.write(ctx, b.options.Schema); err != nil {
		return err
	}
	if err := snapshotAuditSeam(ctx, target, b.options.Protocol, end); err != nil {
		return err
	}
	if err := target.Commit(); err != nil {
		return databaseError(err)
	}
	if b.config.progress != nil {
		b.config.progress()
	}
	return nil
}

func essentialAuditEnd(ctx context.Context, tx *sql.Tx, options stateport.Options) (auditEnd, error) {
	var end auditEnd
	if err := checkProtocol(ctx, tx, options); err != nil {
		return end, err
	}
	layout, err := currentSchema().layout(options.Schema)
	if err != nil {
		return end, err
	}
	if _, err := essentialTableNames(ctx, tx, backupTables(options.Schema)); err != nil {
		return end, err
	}
	if err := checkLayout(ctx, tx, layout); err != nil {
		return end, err
	}
	end.Head, err = auditHead(ctx, tx)
	if err != nil {
		return end, err
	}
	if end.Head.ID > 0 {
		if err := tx.QueryRowContext(ctx, `SELECT created_at FROM audit WHERE id=?`, end.Head.ID).Scan(&end.Time); err != nil {
			return end, databaseError(err)
		}
	}
	if err := auditEndError(end); err != nil {
		return end, err
	}
	return end, nil
}

// The staging file keeps SQLite's own settings, as the history snapshot's does:
// it is only read into the archive and removed with its stage. A restore syncs
// the file it extracts before linking it as a store.
func createBackupTarget(path string) (*sql.DB, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, databaseError(err)
	}
	if err := file.Close(); err != nil {
		return nil, databaseError(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, databaseError(err)
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

type tableBackup struct {
	source, target *sql.Tx
	path           string
	config         snapshotConfig
}

func (b tableBackup) write(ctx context.Context, number int) error {
	layout, err := currentSchema().layout(number)
	if err != nil {
		return err
	}
	if _, err := b.target.ExecContext(ctx, layout); err != nil {
		return databaseError(err)
	}
	tables := backupTables(number)
	names, err := essentialTableNames(ctx, b.source, tables)
	if err != nil {
		return err
	}
	for _, name := range names {
		if !tables[name] {
			continue
		}
		if err := b.copy(ctx, name, number); err != nil {
			return err
		}
		if err := b.progress(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (b tableBackup) copy(ctx context.Context, name string, number int) error {
	if name == "payload_list_refs" {
		return nil // The payload insert trigger copies the projection with its owner.
	}
	if name == "payloads" {
		return b.payloads(ctx)
	}
	if name == "audit_head" {
		_, err := b.target.ExecContext(ctx, `INSERT INTO audit_head VALUES(1,0,?)`, genesis())
		return databaseError(err)
	}
	if name == "sqlite_sequence" {
		if _, err := b.target.ExecContext(ctx, `DELETE FROM sqlite_sequence`); err != nil {
			return databaseError(err)
		}
	}
	query := `SELECT * FROM "` + name + `"`
	if name == "repositories" && number >= 34 {
		// Run inserts reconstruct the derived count for exactly the copied history.
		query = `SELECT id,upstream,name,canonical,archived,ssh_key_fingerprint,0 FROM repositories`
	}
	if name == "issue_leases" {
		// Generated session columns are reconstructed from the stored metadata.
		query = `SELECT issue_id,value,released,observed FROM issue_leases`
	}
	rows, err := b.source.QueryContext(ctx, query)
	if err != nil {
		return databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	columns, err := rows.Columns()
	if err != nil {
		return databaseError(err)
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(columns)), ",")
	statement, err := b.target.PrepareContext(ctx, `INSERT INTO "`+name+`" VALUES(`+marks+`)`)
	if err != nil {
		return databaseError(err)
	}
	defer func() { _ = statement.Close() }()
	return b.rows(ctx, rows, statement)
}

func (b tableBackup) rows(ctx context.Context, rows *sql.Rows, statement *sql.Stmt) error {
	columns, err := rows.Columns()
	if err != nil {
		return databaseError(err)
	}
	values := make([]any, len(columns))
	pointers := make([]any, len(columns))
	for i := range values {
		pointers[i] = &values[i]
	}
	copied := 0
	for rows.Next() {
		if err := rows.Scan(pointers...); err != nil {
			return databaseError(err)
		}
		if _, err := statement.ExecContext(ctx, values...); err != nil {
			return databaseError(err)
		}
		copied++
		if copied%128 == 0 {
			if err := b.progress(ctx); err != nil {
				return err
			}
		}
	}
	return databaseError(rows.Err())
}

func (b tableBackup) progress(ctx context.Context) error {
	size, err := databaseSize(ctx, b.target, b.config.limit)
	if err != nil {
		return err
	}
	guard := spaceGuard{parent: filepath.Dir(b.path), path: b.path, size: size, free: b.config.free}
	if err := guard.check(); err != nil {
		return err
	}
	if b.config.progress != nil {
		b.config.progress()
	}
	return nil
}

// Scope is a checked archive fact, not an unchecked manifest label.
func verifyEssentialSnapshot(ctx context.Context, tx *sql.Tx, number int) (bool, error) {
	tables := backupTables(number)
	names, err := essentialTableNames(ctx, tx, tables)
	if err != nil {
		return false, err
	}
	for _, name := range names {
		if tables[name] || name == "audit" {
			continue
		}
		var present bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM "`+name+`")`).Scan(&present); err != nil {
			return false, databaseError(err)
		}
		if present {
			return false, nil
		}
	}
	if slices.Contains(names, "payloads") {
		return verifyEssentialPayloads(ctx, tx)
	}
	return true, nil
}

func essentialTableNames(ctx context.Context, tx *sql.Tx, tables map[string]bool) ([]string, error) {
	names, err := backupTableNames(ctx, tx)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		if _, ok := tables[name]; !ok {
			return nil, measuredRefusal(unknownBackupTable, fmt.Sprintf("Table %q is outside the essential backup catalogue.", name))
		}
	}
	return names, nil
}

func backupTableNames(ctx context.Context, tx *sql.Tx) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name NOT GLOB 'sqlite_stat*' ORDER BY name='sqlite_sequence', name`)
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, databaseError(err)
		}
		names = append(names, name)
	}
	return names, databaseError(rows.Err())
}
