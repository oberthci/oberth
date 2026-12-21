package store

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestSchema34IndexesExistingBranchDeliveries(t *testing.T) {
	path, fixture := migrationFixturePath(t, 33)
	old := pool(path, "rw", testOptions(), 1)
	_, err := old.ExecContext(t.Context(), `INSERT INTO publications(id,repo_id,run_id,status,value)
 VALUES('branch-delivery',?,?,'delivered','{"ref":"refs/heads/main","updated_at":"2026-11-16T12:00:00.1Z"}')`, fixture.Repository.ID, fixture.Run.ID)
	requireOK(t, err)
	before := migrationPreservedRows(t, old)
	requireOK(t, old.Close())

	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	requireOK(t, checkSchema(t.Context(), s.readers, Schema))
	assertMigrationPreservedRows(t, s.readers, before)
	assertMigrationRecords(t, s, fixture)
	query := `SELECT id FROM publications WHERE repo_id=? AND status='delivered'
 AND json_extract(value,'$.ref')=? ORDER BY rtrim(json_extract(value,'$.updated_at'),'Z') DESC LIMIT 1`
	args := []any{fixture.Repository.ID, "refs/heads/main"}
	if plan := boundQueryPlan(t, s, query, args); !strings.Contains(plan, "publication_branch_delivery") {
		t.Fatal("migration did not install the branch lookup", plan)
	}
	var id string
	requireOK(t, s.readers.QueryRowContext(t.Context(), query, args...).Scan(&id))
	if id != "branch-delivery" {
		t.Fatal("existing delivery absent from migrated index", id)
	}
}

func TestRepositoryBranchMigrationTimingAtEightThousandRuns(t *testing.T) {
	if os.Getenv("REPOSITORY_LIST_TIMING") == "" {
		t.Skip("opt-in migration measurement")
	}
	source, _ := repositoryListCostFixture(t, 8000)
	requireOK(t, source.Close())
	path, _ := migrationFixturePath(t, 33)
	old := pool(path, "rw", testOptions(), 1)
	_, err := old.ExecContext(t.Context(), "ATTACH DATABASE ? AS cost", source.path)
	requireOK(t, err)
	for _, table := range []string{"upstreams", "repositories", "payloads", "runs", "promotions", "publications"} {
		columns, where := "*", ""
		if table == "runs" {
			columns = "id,repo_id,ref,status,release,origin,summary,admission,step_count,steps_planned_exact,steps_pending"
			where = " WHERE id NOT IN ('list-cost-seed','list-cost-1')"
		}
		if table == "promotions" || table == "publications" {
			where = " WHERE run_id<>'list-cost-1'"
		}
		destination := "main." + table
		if columns != "*" {
			destination += "(" + columns + ")"
		}
		_, err = old.ExecContext(t.Context(), "INSERT OR IGNORE INTO "+destination+" SELECT "+columns+" FROM cost."+table+where)
		if err != nil {
			t.Fatalf("copy migration fixture table %s: %v", table, err)
		}
	}
	var runs int
	requireOK(t, old.QueryRowContext(t.Context(), "SELECT count(*) FROM runs").Scan(&runs))
	if runs != 8000 {
		t.Fatal("wrong migration fixture size", runs)
	}
	requireOK(t, checkLayout(t.Context(), old, baseline33))
	requireOK(t, old.Close())
	start := time.Now() //nolint:forbidigo // Diagnostic measurement without a wall-time assertion.
	s, err := Open(t.Context(), path, testOptions())
	elapsed := time.Since(start) //nolint:forbidigo // Include the complete transactional migration and open.
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	requireOK(t, checkSchema(t.Context(), s.readers, Schema))
	t.Logf("schema 33 -> %d, runs=%d elapsed=%s", Schema, runs, elapsed)
}
