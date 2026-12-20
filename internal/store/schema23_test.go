package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func TestIssueStateMigrationAtomic(t *testing.T) {
	for _, rollback := range []bool{false, true} {
		t.Run(map[bool]string{false: "upgrade", true: "rollback"}[rollback], func(t *testing.T) {
			checkIssueStateMigration(t, rollback)
		})
	}
}

func TestIssueWaitingMigrationKeepsReasonedFacts(t *testing.T) {
	path, _ := migrationFixturePath(t, 22)
	db := pool(path, "rw", testOptions(), 1)
	defer func() { requireOK(t, db.Close()) }()
	_, err := db.ExecContext(t.Context(), `UPDATE issues SET value=json_set(value,'$.work_status','waiting','$.waiting_reason',CASE id WHEN 90 THEN '' ELSE 'Needs input' END)`)
	requireOK(t, err)
	target := currentSchema()
	target.number, target.baseline = 23, baseline23
	requireOK(t, migrate(t.Context(), db, testOptions().Protocol, target))
	for id, want := range map[int]string{90: "", 50: "waiting"} {
		var status string
		requireOK(t, db.QueryRowContext(t.Context(), `SELECT json_extract(value,'$.work_status') FROM issues WHERE id=?`, id).Scan(&status))
		if status != want {
			t.Fatal("migration invented or lost a waiting fact", id, status, want)
		}
	}
}

func checkIssueStateMigration(t *testing.T, rollback bool) {
	t.Helper()
	path, fixture := migrationFixturePath(t, 22)
	db := pool(path, "rw", testOptions(), 1)
	defer func() { requireOK(t, db.Close()) }()
	var before string
	requireOK(t, db.QueryRowContext(t.Context(), `SELECT group_concat(value) FROM (SELECT value FROM issues ORDER BY id)`).Scan(&before))
	target := currentSchema()
	if rollback {
		step := target.migrations[22]
		apply := step.apply
		step.apply = func(ctx context.Context, tx *sql.Tx) error {
			if err := apply(ctx, tx); err != nil {
				return err
			}
			return errors.New("injected issue migration failure")
		}
		target.migrations[22] = step
	}
	err := migrate(t.Context(), db, testOptions().Protocol, target)
	if rollback {
		if err == nil {
			t.Fatal("failure committed")
		}
		requireOK(t, checkLayout(t.Context(), db, baseline22))
		var after string
		var number int
		requireOK(t, db.QueryRowContext(t.Context(), `SELECT group_concat(value) FROM (SELECT value FROM issues ORDER BY id)`).Scan(&after))
		requireOK(t, db.QueryRowContext(t.Context(), `SELECT schema_number FROM protocol`).Scan(&number))
		if before != after || number != 22 {
			t.Fatal("failure left rewritten rows or advanced schema")
		}
		return
	}
	requireOK(t, err)
	var retired int
	requireOK(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM issues WHERE json_extract(value,'$.work_status') IN ('todo','active') OR json_type(value,'$.stale') IS NOT NULL`).Scan(&retired))
	if retired != 0 {
		t.Fatal("retired facts survived migration", retired)
	}
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	assertMigrationRecords(t, s, fixture)
}
