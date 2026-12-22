package store

import (
	"database/sql"
	"reflect"
	"strings"
	"testing"
)

func TestRepositoryRetentionStreamsSelectedPayloads(t *testing.T) {
	s, repos := groupListCostStore(t)
	page, args := runListSelection(repositoryListCostFilter(repos), 0)
	rows, err := s.readers.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+runRepositoryHistoryQuery(page, true), args...)
	requireOK(t, err)
	defer func() { requireOK(t, rows.Close()) }()
	streamed, parsed := false, false
	for rows.Next() {
		var id, parent, unused int
		var detail string
		requireOK(t, rows.Scan(&id, &parent, &unused, &detail))
		if detail == "CO-ROUTINE selected" {
			streamed = true
		}
		if detail == "MATERIALIZE parsed" {
			parsed = true
		}
		if strings.Contains(detail, "MATERIALIZE selected") {
			t.Error("retention copies wide raw admissions into a second temporary table")
		}
	}
	requireOK(t, rows.Err())
	if !streamed || !parsed {
		t.Error("raw payloads must stream and each converted body must be owned once")
	}
}

func TestRepositoryRetentionBoundsPlanArrayWork(t *testing.T) {
	for _, distinct := range []bool{false, true} {
		s, repos := groupListCostStore(t)
		if distinct {
			_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET admission=json_set(admission,'$.plan.entries[110].name',printf('test %03d',500+repo_id))`)
			requireOK(t, err)
		}
		page, args := runListSelection(repositoryListCostFilter(repos), 0)
		// Count actual array path evaluations, including the type check. Replacing
		// just the path argument leaves SQLite's extraction and join work intact.
		query := strings.ReplaceAll(runRepositoryHistoryQuery(page, true), "'$.plan.entries'", "CASE WHEN oberth_test_holdsql_visit(1) THEN '$.plan.entries' END")
		holdSQLVisits.Store(0)
		rows, _, _ := holdSQLWork(t, s, query, args)
		if visits := holdSQLVisits.Load(); rows != len(repos) || visits <= 0 || visits > 4*int64(rows)+8 {
			t.Fatalf("distinct=%t rows=%d plan array inspections=%d; want linear comparison and traversal work", distinct, rows, visits)
		}
		// Conversion belongs before extraction and comparison, exactly once too.
		body := "jsonb(" + strings.Replace(runAdviceBody, "THEN runs.admission END", "THEN CAST(runs.admission AS TEXT) END", 1) + ")"
		query = strings.ReplaceAll(runRepositoryHistoryQuery(page, true), body, "CASE WHEN oberth_test_holdsql_visit(1) THEN "+body+" END")
		holdSQLVisits.Store(0)
		rows, _, _ = holdSQLWork(t, s, query, args)
		if visits := holdSQLVisits.Load(); rows != len(repos) || visits != int64(rows) {
			t.Fatalf("distinct=%t rows=%d admission conversions=%d; want one per row", distinct, rows, visits)
		}
	}
}

func TestRepositoryRetentionKeepsProjectedRowsCompact(t *testing.T) {
	s, repos := groupListCostStore(t)
	page, args := runListSelection(repositoryListCostFilter(repos), 0)
	query := runRepositoryHistoryQuery(page, true)
	// The builder places its final SELECT on its own line. Inspect the same
	// admitted table directly, before export joining and result decoding.
	last := strings.LastIndex(query, "\nSELECT ")
	if last < 0 {
		t.Fatal("missing result selection")
	}
	rows, err := s.readers.QueryContext(t.Context(), query[:last]+"\nSELECT * FROM admitted", args...)
	requireOK(t, err)
	defer func() { requireOK(t, rows.Close()) }()
	columns, err := rows.Columns()
	requireOK(t, err)
	values := make([]sql.RawBytes, len(columns))
	dest := make([]any, len(values))
	for i := range dest {
		dest[i] = &values[i]
	}
	count := 0
	for rows.Next() {
		requireOK(t, rows.Scan(dest...))
		count++
		for i, v := range values {
			if len(v) > 8192 {
				t.Errorf("projected %s has %d bytes; keep retained rows compact", columns[i], len(v))
			}
		}
	}
	requireOK(t, rows.Err())
	if count != len(repos) {
		t.Fatalf("materialized rows=%d want %d", count, len(repos))
	}
}

func TestRepositoryRetentionIteratesPlanArraysInPlace(t *testing.T) {
	s, repos := groupListCostStore(t)
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET admission=json_set(admission,'$.plan.entries[110].name',printf('test %03d',500+repo_id))`)
	requireOK(t, err)
	page, args := runListSelection(repositoryListCostFilter(repos), 0)
	query := runRepositoryHistoryQuery(page, true)
	// Observe copies only in row projection; the homogeneous-plan probe may
	// extract arrays for exact comparison, but iteration must not copy them.
	start := strings.Index(query, "), admitted AS MATERIALIZED (")
	if start < 0 {
		t.Fatal("missing compact row projection")
	}
	end := strings.Index(query[start:], "), binding_sets AS (")
	if end < 0 {
		t.Fatal("missing export facts")
	}
	end += start
	copyArray := "jsonb_extract(runs.advice_body,'$.plan.entries')"
	observed := strings.ReplaceAll(query[start:end], copyArray, "CASE WHEN oberth_test_holdsql_visit(1) THEN "+copyArray+" END")
	query = query[:start] + observed + query[end:]
	holdSQLVisits.Store(0)
	rows, _, _ := holdSQLWork(t, s, query, args)
	if visits := holdSQLVisits.Load(); rows != len(repos) || visits != 0 {
		t.Fatalf("rows=%d iteration array copies=%d", rows, visits)
	}
}

func TestRepositoryProjectionBuildAllocationBudget(t *testing.T) {
	var query string
	allocations := testing.AllocsPerRun(20, func() { query = runRepositoryHistoryQuery("SELECT sequence AS page_sequence FROM runs LIMIT 19", true) })
	if len(query) == 0 {
		t.Fatal("empty projection")
	}
	t.Logf("repository SQL construction allocations=%v", allocations)
	if allocations > 32 {
		t.Fatalf("repository SQL construction allocations=%v", allocations)
	}
}

func TestRepositoryHomogeneousAdviceMatchesReleasedProjection(t *testing.T) {
	s, repos := repositoryListCostFixture(t, 861)
	page, args := runListSelection(repositoryListCostFilter(repos), 0)
	for _, mutation := range []string{
		`UPDATE runs SET admission=json_set(admission,'$.plan.entries',json('[{"plan_path":"","name":"root"},{"plan_path":"build","name":"build","hold_refusal":"commit required","credential_reason":"qualified"}]'))`,
		`UPDATE runs SET admission=json_set(admission,'$.plan.entries[1].name',printf('branch %d',repo_id))`,
		`UPDATE runs SET admission=json_set(admission,'$.plan.entries[1].name',CASE WHEN repo_id=19 THEN 'different' ELSE 'build' END)`,
		`UPDATE runs SET admission=json_set(admission,'$.plan.entries[1].name','build'),summary=json_set(summary,'$.failure.failed_step',CASE WHEN repo_id%2=0 THEN '' ELSE 'build' END)`,
		`UPDATE runs SET admission=CAST(jsonb(admission) AS BLOB)`,
		`UPDATE runs SET admission=CAST(admission AS TEXT)`,
	} {
		_, err := s.writer.ExecContext(t.Context(), mutation)
		requireOK(t, err)
		tx, err := s.readers.BeginTx(t.Context(), nil)
		requireOK(t, err)
		got, _, err := s.readCachedHistory(t.Context(), tx, runRowRead{query: runRepositoryHistoryQuery(page, true) + " ORDER BY runs.sequence DESC", args: args})
		requireOK(t, err)
		requireOK(t, tx.Rollback())
		want := differentialHistory(t, s, runHistoryQuery(page, false), args)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("homogeneous/mixed advice changed after %s", mutation)
		}
	}
}
