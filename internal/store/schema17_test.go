package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
)

func frozenSchema16() schemaDefinition {
	d := currentSchema()
	delete(d.migrations, 16)
	d.number, d.baseline = 16, baseline16
	return d
}

func TestSchema16To17StatisticsIndexesAndRollback(t *testing.T) {
	path, fixture := migrationFixturePath(t, 15)
	s, err := open(t.Context(), path, testOptions(), frozenSchema16())
	requireOK(t, err)
	requireOK(t, s.Close())
	target := currentSchema()
	step := target.migrations[16]
	target.migrations[16] = schemaMigration{baseline: step.baseline, apply: func(ctx context.Context, tx *sql.Tx) error {
		if err := step.apply(ctx, tx); err != nil {
			return err
		}
		return errors.New("statistics index migration interrupted")
	}}
	if _, err = open(t.Context(), path, testOptions(), target); err == nil {
		t.Fatal("interrupted migration committed")
	}
	s, err = open(t.Context(), path, testOptions(), frozenSchema16())
	requireOK(t, err)
	assertMigrationRecords(t, s, fixture)
	requireOK(t, checkLayout(t.Context(), s.readers, baseline16))
	requireOK(t, s.Close())
	s, err = Open(t.Context(), path, testOptions())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	assertMigrationRecords(t, s, fixture)
	requireOK(t, checkLayout(t.Context(), s.readers, baseline))
	rows, err := s.readers.QueryContext(t.Context(), `EXPLAIN QUERY PLAN SELECT id FROM runs INDEXED BY assist_stats_window WHERE `+assistStatsTime+`>=julianday(?) AND `+assistStatsTime+`<julianday(?) ORDER BY `+assistStatsTime+` DESC,sequence DESC LIMIT 1000`, "2026-11-15", "2026-11-17")
	requireOK(t, err)
	defer rows.Close()
	plan := ""
	for rows.Next() {
		var id, parent, unused int
		var detail string
		requireOK(t, rows.Scan(&id, &parent, &unused, &detail))
		plan += detail
	}
	requireOK(t, rows.Err())
	if !strings.Contains(plan, "SEARCH runs USING INDEX assist_stats_window") || strings.Contains(plan, "TEMP B-TREE") {
		t.Fatal("window is not an indexed seek", plan)
	}
}
