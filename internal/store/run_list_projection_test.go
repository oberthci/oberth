package store

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestRunListDoesNotDecodeDiscardedSteps(t *testing.T) {
	for _, fullFirst := range []bool{false, true} {
		t.Run(fmt.Sprint("full_first=", fullFirst), func(t *testing.T) {
			s, repos := sizedListCostFixture(t, 120)
			steps := make([]map[string]any, 111)
			for i := range steps {
				steps[i] = map[string]any{"name": fmt.Sprint("invented step ", i), "status": "passed", "detail": strings.Repeat("Invented step detail. ", 30)}
			}
			_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.steps',json(?),'$.next_step_offset',111)`, encode(steps))
			requireOK(t, err)
			probe := probeQueries(t, s)
			base := stateport.RunListFilter{RunFilter: stateport.RunFilter{Limit: 50}, TodaySince: s.options.Clock()}
			selected, since, ref := base, base, base
			selected.SelectedRepos = []string{repos[0]}
			since.Since = s.options.Clock().Add(-48 * time.Hour)
			ref.Ref = "refs/heads/main"
			if fullFirst {
				assertFullRunSteps(t, s)
			}
			for _, f := range []stateport.RunListFilter{base, selected, since, ref} {
				checkRunListProjection(t, s, probe, f)
			}
			assertFullRunSteps(t, s)
		})
	}
}

func checkRunListProjection(t *testing.T, s *Store, probe *queryProbe, f stateport.RunListFilter) {
	t.Helper()
	for _, phase := range []string{"first", "after_commit", "warm"} {
		if phase == "after_commit" {
			commitListNoise(t, s)
		}
		probe.takeQueries()
		cutoff := s.options.Clock().Add(-time.Hour)
		got, err := s.ReadRunList(t.Context(), f, &cutoff, func(stateport.Run) bool { return false })
		requireOK(t, err)
		if len(got.Runs) == 0 {
			t.Fatal("fixture did not select a page", f)
		}
		assertRunListProjectionBytes(t, s, probe.takeQueries())
		compareRunListProjection(t, s, got.Runs)
		if f.SelectedRepos == nil && f.Since.IsZero() && f.Ref == "" {
			assertFullRunSteps(t, s)
		}
	}
}

func assertFullRunSteps(t *testing.T, s *Store) {
	t.Helper()
	rows, err := s.Runs(t.Context(), stateport.RunFilter{Limit: 50})
	requireOK(t, err)
	if len(rows) != 50 || len(rows[0].Steps) != 111 || rows[0].NextStepOffset == nil {
		t.Fatal("list projection poisoned full history", len(rows))
	}
}

func TestRunListProjectionKeepsDescendingOrder(t *testing.T) {
	s, _ := sizedListCostFixture(t, 3)
	tx, err := s.readers.BeginTx(t.Context(), nil)
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	for _, retain := range []bool{false, true} {
		scope := runFacetPageSelection{key: "list:order", sequences: `[1,2,3]`, reuseRows: retain}
		rows, err := s.runListRows(t.Context(), tx, scope, 0)
		requireOK(t, err)
		if len(rows) != 3 || rows[0].Sequence != 3 || rows[2].Sequence != 1 {
			t.Fatalf("list projection changed page order: retained=%t rows=%v", retain, rows)
		}
	}
}

// Read the actual projected summary before Go decoding, not the retained raw
// fingerprint column. An unrelated commit may still read raw bytes to validate
// cached dependencies; it must not decode step arrays discarded by the service.
func assertRunListProjectionBytes(t *testing.T, s *Store, queries []probedQuery) {
	t.Helper()
	for _, q := range queries {
		if !strings.Contains(q.text, " AS advice_body") {
			continue
		}
		rows, err := s.readers.QueryContext(t.Context(), q.text, q.args...)
		requireOK(t, err)
		columns, err := rows.Columns()
		requireOK(t, err)
		values := make([]sql.RawBytes, len(columns))
		dest := make([]any, len(values))
		for i := range dest {
			dest[i] = &values[i]
		}
		for rows.Next() {
			requireOK(t, rows.Scan(dest...))
			if len(values[3]) > 4000 {
				t.Errorf("run list decoded discarded step payload: %d bytes", len(values[3]))
			}
		}
		requireOK(t, rows.Err())
		requireOK(t, rows.Close())
	}
}

// Freeze the full history projection and apply the exact two assignments in
// Service.runListPage. Every field that reaches the service stays byte-identical.
func compareRunListProjection(t *testing.T, s *Store, got []stateport.Run) {
	t.Helper()
	sequences := make([]int64, len(got))
	for i, r := range got {
		sequences[i] = r.Sequence
		if len(r.Steps) != 0 || r.NextStepOffset != nil {
			t.Error("run list retained steps discarded by the service")
		}
	}
	tx, err := s.readers.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	want, _, err := readHistoryRows(t.Context(), tx, runHistoryQuery(`SELECT value AS page_sequence FROM json_each(?)`, false), []any{encode(sequences)})
	requireOK(t, err)
	for i := range want {
		want[i].Steps = nil
		want[i].NextStepOffset = nil
		want[i].Patched = got[i].Patched
	}
	if encode(got) != encode(want) {
		t.Fatal("list projection changed retained history fields")
	}
}
