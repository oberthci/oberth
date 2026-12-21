package store

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestObservationAccountingSchema26Upgrade(t *testing.T) {
	fresh := testStore(t)
	requireOK(t, checkLayout(t.Context(), fresh.readers, baseline))
	for _, number := range []int{24, 25} {
		t.Run(strconv.Itoa(number), func(t *testing.T) {
			path, fixture := migrationFixturePath(t, number)
			source := pool(path, "ro", testOptions(), 1)
			before := migrationPreservedRows(t, source)
			if number == 25 {
				var causes int
				requireOK(t, source.QueryRowContext(t.Context(), `SELECT count(DISTINCT cause) FROM assist_cycles WHERE cause IN ('native deadline','notice window','assist window','4h hold cap')`).Scan(&causes))
				if causes != 4 {
					t.Fatal("schema 25 fixture lacks hold expiry causes", causes)
				}
			}
			requireOK(t, source.Close())
			s, err := Open(t.Context(), path, testOptions())
			requireOK(t, err)
			t.Cleanup(func() { requireOK(t, s.Close()) })
			requireOK(t, checkSchema(t.Context(), s.readers, Schema))
			requireOK(t, checkLayout(t.Context(), s.readers, baseline))
			assertMigrationRecords(t, s, fixture)
			assertNoObservationAccounting(t, s.readers)
			assertMigrationPreservedRows(t, s.readers, before)
			requireOK(t, s.Close())
			s, err = Open(t.Context(), path, testOptions())
			requireOK(t, err)
			assertMigrationRecords(t, s, fixture)
			assertNoObservationAccounting(t, s.readers)
		})
	}
}

func migrationPreservedRows(t *testing.T, db *sql.DB) map[string][]string {
	t.Helper()
	tx, err := db.BeginTx(t.Context(), nil)
	requireOK(t, err)
	names, err := backupTableNames(t.Context(), tx)
	requireOK(t, err)
	requireOK(t, tx.Rollback())
	rows := make(map[string][]string)
	for _, name := range names {
		if name != "protocol" && name != "observation_owners" {
			rows[name] = migrationTableRows(t, db, name)
		}
	}
	return rows
}

func assertMigrationPreservedRows(t *testing.T, db *sql.DB, before map[string][]string) {
	t.Helper()
	for name, want := range before {
		if got := migrationTableRows(t, db, name); !reflect.DeepEqual(got, want) {
			t.Fatalf("upgrade changed existing rows in %s", name)
		}
	}
}

func TestObservationAccountingSchema26Rollback(t *testing.T) {
	for _, number := range []int{24, 25} {
		t.Run(strconv.Itoa(number), func(t *testing.T) {
			path, fixture := migrationFixturePath(t, number)
			target := currentSchema()
			step := target.migrations[25]
			target.migrations[25] = schemaMigration{baseline: step.baseline, apply: func(ctx context.Context, tx *sql.Tx) error {
				if err := step.apply(ctx, tx); err != nil {
					return err
				}
				return errors.New("injected accounting migration failure")
			}}
			if s, err := open(t.Context(), path, testOptions(), target); err == nil {
				requireOK(t, s.Close())
				t.Fatal("failed accounting migration committed")
			}
			s, err := open(t.Context(), path, testOptions(), schemaDefinition{number: number, baseline: target.migrations[number].baseline})
			requireOK(t, err)
			defer func() { requireOK(t, s.Close()) }()
			assertMigrationRecords(t, s, fixture)
			var owners int
			requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM sqlite_master WHERE name='observation_owners'`).Scan(&owners))
			if owners != 0 {
				t.Fatal("rolled back migration retained accounting table")
			}
		})
	}
}

func migrationTableRows(t *testing.T, db *sql.DB, name string) []string {
	t.Helper()
	if name == "issues" {
		return backupSelectedRows(t, db, name,
			"id,revision,upstream,repo,state,CASE WHEN json_valid(value) THEN json_remove(value,'$.work_status','$.waiting_reason','$.waiting_detail') ELSE value END")
	}
	// Step 34 adds derived facts; compare every original repository and run column.
	if name == "repositories" {
		return backupSelectedRows(t, db, name, "id,upstream,name,canonical,archived,ssh_key_fingerprint")
	}
	if name == "runs" {
		return backupSelectedRows(t, db, name, "sequence,id,repo_id,ref,status,release,origin,summary,admission,findings,revision,evidence_complete,evidence_sequence,evidence_expected,evidence_received,step_count,steps_planned_exact,steps_pending,steps_queued,steps_running,steps_passed,steps_failed,steps_skipped,steps_unknown,archive_generation,archive_handoff,archive_unknown,archive_trimmed")
	}
	if name == "assist_cycles" {
		return backupSelectedRows(t, db, name, strings.TrimSuffix(assistCycleColumns, ",fix_sha"))
	}
	return backupRows(t, db, name)
}
