package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func frozenSchema11() schemaDefinition {
	current := currentSchema()
	delete(current.migrations, 11)
	return schemaDefinition{number: 11, baseline: baseline11, migrations: current.migrations}
}

func TestSchema11To12RetainsHistoryAndIndexesAssistIdentity(t *testing.T) {
	path, fixture := migrationFixturePath(t, 11)
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	assertMigrationRecords(t, s, fixture)
	var trimmed int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT archive_trimmed FROM runs WHERE id=?`, fixture.Run.ID).Scan(&trimmed))
	if trimmed != 0 {
		t.Fatal("migration invented trim authority")
	}
	requireOK(t, checkLayout(t.Context(), s.readers, baseline))
	_, err = s.writer.ExecContext(t.Context(), `DROP INDEX assist_audit_cycle`)
	requireOK(t, err)
	requireOK(t, s.Close())
	_, err = Open(t.Context(), path, testOptions())
	requireCode(t, err, publicerr.SchemaRefused)
}

func TestSchema12MigrationRollback(t *testing.T) {
	path, fixture := migrationFixturePath(t, 11)
	target := currentSchema()
	step := target.migrations[11]
	target.migrations[11] = schemaMigration{baseline: step.baseline, apply: func(ctx context.Context, tx *sql.Tx) error {
		if err := step.apply(ctx, tx); err != nil {
			return err
		}
		return errors.New("migration interrupted")
	}}
	if _, err := open(t.Context(), path, testOptions(), target); err == nil {
		t.Fatal("interrupted migration committed")
	}
	s, err := open(t.Context(), path, testOptions(), frozenSchema11())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	assertMigrationRecords(t, s, fixture)
	requireOK(t, checkLayout(t.Context(), s.readers, baseline11))
}

func TestAssistBannerUsesExactCycleIndex(t *testing.T) {
	s := testStore(t)
	plan := queryPlan(t, s, strings.ReplaceAll(assistBannerSQL, "?", "1"))
	if !strings.Contains(plan, "SEARCH audit USING INDEX assist_audit_cycle") || !strings.Contains(plan, "SEARCH audit USING INDEX assist_audit_failure") || strings.Contains(plan, "TEMP B-TREE") {
		t.Fatal("banner scans or sorts audit history", plan)
	}
}

func TestPickupMigrationUsesOneIndexedAuditPass(t *testing.T) {
	path, _ := migrationFixturePath(t, 10)
	s, err := open(t.Context(), path, testOptions(), frozenSchema10())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	tx, err := s.writer.BeginTx(t.Context(), nil)
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(t.Context(), assistAuditIndex+`DROP INDEX assist_open_node; DROP TRIGGER assist_cycle_terminal; ALTER TABLE assist_cycles RENAME TO assist_cycles_v10;`+pickupAssistMigration)
	requireOK(t, err)
	rows, err := tx.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+pickupAssistCopy)
	requireOK(t, err)
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var id, parent, unused int
		var detail string
		requireOK(t, rows.Scan(&id, &parent, &unused, &detail))
		plan.WriteString(detail + "\n")
	}
	requireOK(t, rows.Err())
	text := plan.String()
	if strings.Count(text, "SCAN audit USING INDEX assist_audit_cycle") != 1 || strings.Contains(text, "CORRELATED") {
		t.Fatal("pickup migration repeats history scans", text)
	}
	if !strings.Contains(text, "SEARCH a USING INTEGER PRIMARY KEY") {
		t.Fatal("first operator not keyed by audit id", text)
	}
}
