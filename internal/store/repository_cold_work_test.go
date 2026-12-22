package store

import (
	"database/sql"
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
		if detail == "CO-ROUTINE parsed" {
			parsed = true
		}
		if strings.Contains(detail, "MATERIALIZE selected") || strings.Contains(detail, "MATERIALIZE parsed") {
			t.Error("retention copies wide raw admissions into a second temporary table")
		}
	}
	requireOK(t, rows.Err())
	if !streamed || !parsed {
		t.Error("raw and converted payloads must stream into the retained projection")
	}
}

func TestRepositoryRetentionInspectsEachPlanArrayOnce(t *testing.T) {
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
		if visits := holdSQLVisits.Load(); rows != len(repos) || visits != 2*int64(rows) {
			t.Fatalf("distinct=%t rows=%d plan array inspections=%d; want one type check and extraction per row", distinct, rows, visits)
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

func TestRepositoryRetentionKeepsWideBodiesOutOfMaterialization(t *testing.T) {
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
				t.Errorf("materialized %s has %d bytes; wide admission must stream", columns[i], len(v))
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
	page, args := runListSelection(repositoryListCostFilter(repos), 0)
	rows, err := s.readers.QueryContext(t.Context(), "EXPLAIN "+runRepositoryHistoryQuery(page, true), args...)
	requireOK(t, err)
	defer func() { requireOK(t, rows.Close()) }()
	paths := map[int]bool{}
	var extracts []int
	for rows.Next() {
		var addr, p1, p2, p3, p5 int
		var opcode string
		var p4, comment sql.NullString
		requireOK(t, rows.Scan(&addr, &opcode, &p1, &p2, &p3, &p4, &p5, &comment))
		if opcode == "String8" && p4.String == "$.plan.entries" {
			paths[p2] = true
		}
		if (opcode == "Function" || opcode == "PureFunc") && strings.HasPrefix(p4.String, "jsonb_extract(") {
			extracts = append(extracts, p2)
		}
	}
	requireOK(t, rows.Err())
	for _, arg := range extracts {
		if paths[arg+1] {
			t.Error("projection copies the full plan array before iterating it")
		}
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
