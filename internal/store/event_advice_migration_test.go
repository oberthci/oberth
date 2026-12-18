package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestEventAdviceMigrationPreservesFacts(t *testing.T) {
	path, fixture := migrationFixturePath(t, 28)
	db := pool(path, "rw", testOptions(), 1)
	for i, row := range []struct{ kind, data, next string }{
		{"run.held", `{"run_id":"migration-run","step":"build","hold_generation":2,"first_command":"oberth run logs migration-run --step build","guidance":"invented guidance"}`, `"oberth run get migration-run"`},
		{"run.hold_ended", `{"run_id":"migration-run","node_id":"node-build","pod_uid":"pod-build","hold_generation":2,"first_command":"oberth run logs migration-run --step build","outcome":"resumed","participants":[]}`, `""`},
		{"run.held", `{"first_command":{"name":"run_logs","arguments":{"id":"migration-run","step":"build"}}}`, `null`},
		{"run.finished", `{"first_command":"invented authored value","next_command":"invented authored value"}`, `{"name":"run_get","arguments":{"id":"migration-run"}}`},
		// v0.30.62 and v0.30.63 wrote an empty command on hold-end records.
		{"run.hold_ended", `{"run_id":"migration-run","node_id":"node-build","pod_uid":"pod-build","hold_generation":2,"first_command":"","outcome":"resumed","participants":[]}`, `null`},
	} {
		_, err := db.ExecContext(t.Context(), `INSERT INTO events(repo,kind,dedupe,at,value) VALUES(?,?,?,'2026-11-16T12:00:00Z',json_object('kind',?,'run_id','migration-run','data',json(?),'next_command',json(?)))`, fixture.Repository.Canonical, row.kind, i, row.kind, row.data, row.next)
		requireOK(t, err)
	}
	before := eventAdviceRows(t, db)
	requireOK(t, db.Close())
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	defer s.Close()
	after := eventAdviceRows(t, s.readers)
	for _, key := range []string{"0", "1", "4"} {
		var want string
		paths := `SELECT json_remove(?,'$.next_command','$.data.first_command')`
		if key == "4" {
			paths = `SELECT json_remove(?,'$.data.first_command')`
		}
		requireOK(t, s.readers.QueryRowContext(t.Context(), paths, before[key]).Scan(&want))
		if after[key] != want {
			t.Fatal("migration changed historical facts", key)
		}
	}
	for _, key := range []string{"2", "3"} {
		if after[key] != before[key] {
			t.Fatal("migration rewrote current advice or authored fields", key)
		}
	}
	assertMigrationRecords(t, s, fixture)
	page, err := s.Events(t.Context(), stateport.EventFilter{Repositories: []string{fixture.Repository.Canonical}, Kinds: []model.EventKind{model.EventRunHeld, model.EventRunHoldEnded, model.EventRunFinished}, Limit: 100, InitialHistory: true})
	requireOK(t, err)
	if len(page.Events) < 5 {
		t.Fatal("migrated events are unreadable")
	}
}

func TestEventAdviceMigrationRollsBack(t *testing.T) {
	path, _ := migrationFixturePath(t, 28)
	db := pool(path, "rw", testOptions(), 1)
	_, err := db.ExecContext(t.Context(), `INSERT INTO events(repo,kind,dedupe,at,value) VALUES('origin/team/repo','run.hold_ended','previous-end','2026-11-16T12:00:00Z','{"data":{"first_command":"invented old advice"},"next_command":"invented old advice"}')`)
	requireOK(t, err)
	before := eventAdviceRows(t, db)
	requireOK(t, db.Close())
	target := currentSchema()
	step := target.migrations[28]
	target.migrations[28] = schemaMigration{baseline: step.baseline, apply: func(ctx context.Context, tx *sql.Tx) error {
		if err := step.apply(ctx, tx); err != nil {
			return err
		}
		return errors.New("injected migration failure")
	}}
	if s, err := open(t.Context(), path, testOptions(), target); err == nil {
		s.Close()
		t.Fatal("failed migration committed")
	}
	db = pool(path, "ro", testOptions(), 1)
	defer db.Close()
	after := eventAdviceRows(t, db)
	if before["previous-end"] != after["previous-end"] {
		t.Fatal("failed migration rewrote old advice")
	}
	var schema int
	requireOK(t, db.QueryRowContext(t.Context(), `SELECT schema_number FROM protocol`).Scan(&schema))
	if schema != 28 {
		t.Fatal("failed migration advanced schema", schema)
	}
}

func eventAdviceRows(t *testing.T, db *sql.DB) map[string]string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT dedupe,value FROM events`)
	requireOK(t, err)
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var key, value string
		requireOK(t, rows.Scan(&key, &value))
		out[key] = value
	}
	requireOK(t, rows.Err())
	return out
}
