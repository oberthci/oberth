package store

import (
	"strings"
	"testing"
)

func TestRepositoryRetentionStreamsSelectedPayloads(t *testing.T) {
	s, repos := groupListCostStore(t)
	page, args := runListSelection(repositoryListCostFilter(repos), 0)
	rows, err := s.readers.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+runRepositoryHistoryQuery(page, true), args...)
	requireOK(t, err)
	defer func() { requireOK(t, rows.Close()) }()
	streamed := false
	for rows.Next() {
		var id, parent, unused int
		var detail string
		requireOK(t, rows.Scan(&id, &parent, &unused, &detail))
		if detail == "CO-ROUTINE selected" {
			streamed = true
		}
		if strings.Contains(detail, "MATERIALIZE selected") {
			t.Error("retention copies wide raw admissions into a second temporary table")
		}
	}
	requireOK(t, rows.Err())
	if !streamed {
		t.Error("selected payloads must stream into the retained projection")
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
