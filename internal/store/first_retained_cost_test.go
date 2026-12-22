package store

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"math"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestRetainedHistoryTransfersOnlyAdmissionHash(t *testing.T) {
	for _, list := range []bool{false, true} {
		s, repos := groupListCostStore(t)
		probe := probeQueries(t, s)
		f := repositoryListCostFilter(repos)
		var got []stateport.Run
		var err error
		if list {
			probeAuditQueries(t, s, probe)
			f = stateport.RunFilter{Repositories: repos, Limit: 50, Status: "failed"}
			cutoff := s.options.Clock()
			page, e := s.ReadRunList(t.Context(), stateport.RunListFilter{RunFilter: f}, &cutoff, func(stateport.Run) bool { return false })
			requireOK(t, e)
			got = page.Runs
		} else {
			got, err = s.Runs(t.Context(), f)
			requireOK(t, err)
		}
		queries := probe.takeQueries()
		if len(got) == 0 {
			t.Fatal("fixture did not select history")
		}
		assertRetainedInputWidth(t, s, queries)
		page, args := runListSelection(f, 0)
		want := differentialHistory(t, s, runHistoryQuery(page, false), args)
		if list {
			for i := range want {
				want[i].Steps = nil
				want[i].NextStepOffset = nil
			}
		}
		if encode(got) != encode(want) {
			t.Fatal("compact admissions changed history answers")
		}
	}
}

func assertRetainedInputWidth(t *testing.T, s *Store, queries []probedQuery) {
	t.Helper()
	seen := false
	for _, q := range queries {
		if !strings.Contains(q.text, "export_facts.complete") {
			continue
		}
		seen = true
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
			// The final cache inputs are raw summary, admission fingerprint, status
			// and completeness. The entire admission must stay inside SQLite.
			if n := len(values[len(values)-3]); n != sha256.Size {
				t.Fatalf("retained read transferred %d admission bytes; want %d fingerprint bytes", n, sha256.Size)
			}
		}
		requireOK(t, rows.Err())
		requireOK(t, rows.Close())
	}
	if !seen {
		t.Fatal("retained query was not observed")
	}
}

func TestRunInputHashMatchesScannedBytes(t *testing.T) {
	s := testStore(t)
	for _, input := range []any{nil, "", []byte{}, "{}", []byte("{}"), "λ", []byte{0, 255, 1}, int64(-9), float64(1), float64(1e-14), math.Copysign(0, -1), math.Inf(1)} {
		var digest, raw []byte
		requireOK(t, s.readers.QueryRowContext(t.Context(), "SELECT oberth_run_input_hash(?),?", input, input).Scan(&digest, &raw))
		want := sha256.Sum256(raw)
		if !bytes.Equal(digest, want[:]) {
			t.Fatalf("fingerprint changed scanned bytes for %T", input)
		}
	}
}
