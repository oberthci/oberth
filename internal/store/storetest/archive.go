// Package storetest constructs fixtures through the durable store's public operations.
// Spec: docs/plans/c7-durable-state.md#owned-data-and-public-contract
package storetest

import (
	"database/sql"
	"encoding/json"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/stateport"
	"slices"
	"testing"
)

// PurgeSQLPoints is the C7 transaction fault matrix shared with composition tests.
func PurgeSQLPoints() []string {
	return []string{
		"handoff.before-acquire", "handoff.after-acquire", "handoff.before-update", "handoff.after-update", "handoff.after-commit",
		"begin.before-acquire", "begin.after-acquire", "begin.before-protection", "begin.after-protection", "begin.before-insert", "begin.after-insert",
		"logs.purge.begin.before-audit", "logs.purge.begin.after-audit", "logs.purge.begin.before-commit", "logs.purge.begin.after-commit",
		"removal.before-acquire", "removal.after-acquire", "removal.before-update", "removal.after-update", "removal.after-commit",
		"finish.before-acquire", "finish.after-acquire", "finish.before-update", "finish.after-update",
		"logs.purge.finish.before-audit", "logs.purge.finish.after-audit", "logs.purge.finish.before-commit", "logs.purge.finish.after-commit",
	}
}

// PurgeCrashRequest drives only the compiled C7 test process.
type PurgeCrashRequest struct {
	Database, Point string
	IOError         bool
	Snapshot        logcontract.ArchiveSnapshot
	Progress        logcontract.ArchiveRemoval
}

// RetainedArchiveRecords is an independent complete oracle excluding only the
// purge protocol row and its appended audits; callers compare the audit prefix.
func RetainedArchiveRecords(t *testing.T, db *sql.DB) map[string]string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name NOT IN ('purge','audit','audit_head') ORDER BY name`)
	fixtureOK(t, err)
	var tables []string
	for rows.Next() {
		var name string
		fixtureOK(t, rows.Scan(&name))
		tables = append(tables, name)
	}
	fixtureOK(t, rows.Close())
	out := map[string]string{}
	for _, table := range tables {
		query := `SELECT * FROM "` + table + `"`
		r, err := db.QueryContext(t.Context(), query)
		fixtureOK(t, err)
		columns, err := r.Columns()
		fixtureOK(t, err)
		var records []string
		for r.Next() {
			values := make([]any, len(columns))
			targets := make([]any, len(columns))
			for i := range values {
				targets[i] = &values[i]
			}
			fixtureOK(t, r.Scan(targets...))
			records = append(records, fixtureJSON(t, values))
		}
		fixtureOK(t, r.Err())
		fixtureOK(t, r.Close())
		slices.Sort(records)
		out[table] = fixtureJSON(t, records)
	}
	return out
}

func ArchiveAuditHead(t *testing.T, db *sql.DB) stateport.AuditHead {
	t.Helper()
	var h stateport.AuditHead
	fixtureOK(t, db.QueryRowContext(t.Context(), `SELECT id,hash FROM audit_head`).Scan(&h.ID, &h.SHA256))
	return h
}
func fixtureOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func fixtureJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	fixtureOK(t, err)
	return string(b)
}
