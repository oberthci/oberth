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
		// Branch panels use one uncached projection. Generic first pages retain rows.
		f := stateport.RunFilter{Repositories: repos, Limit: 50}
		var got []stateport.Run
		var err error
		if list {
			// ReadRunList starts its snapshot on the audit pool. Move the
			// probed connection pool there, keeping both pools for Close.
			s.readers, s.auditReaders = s.auditReaders, s.readers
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
	checked := 0
	for _, q := range queries {
		if !strings.Contains(q.text, "export_facts.complete") {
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
			checked++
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
	if want := len(s.runRows.values); checked != want {
		t.Fatalf("checked admission width for %d rows, retained %d", checked, want)
	}
}

func TestRunInputHashMatchesScannedBytes(t *testing.T) {
	s := testStore(t)
	for _, input := range []any{nil, "", []byte{}, "{}", []byte("{}"), "λ", "a\x00b", "\xff\x00a", []byte{0, 255, 1}, int64(-9), float64(1), float64(1e-14), math.Copysign(0, -1), math.Inf(1)} {
		var digest, raw []byte
		requireOK(t, s.readers.QueryRowContext(t.Context(), "SELECT oberth_run_input_hash(?),?", input, input).Scan(&digest, &raw))
		want := sha256.Sum256(raw)
		if !bytes.Equal(digest, want[:]) {
			t.Fatalf("fingerprint changed scanned bytes for %T", input)
		}
	}
}

func TestRunRowsAdmissionStorageClass(t *testing.T) {
	// The same bytes can be a readable JSONB plan or unreadable historical TEXT.
	// Change only the storage class, leaving the control revision untouched.
	s, _ := sizedListCostFixture(t, 1)
	f := stateport.RunFilter{Limit: 1}
	cutoff := s.options.Clock()
	for _, tc := range []struct{ storage, reason string }{
		{"BLOB", "credentials withheld"},
		{"TEXT", ""},
		{"BLOB", "credentials withheld"},
	} {
		_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET admission=CAST(jsonb(
 '{"plan":{"entries":[{"credential_reason":"credentials withheld"}]}}') AS `+tc.storage+`) WHERE id='list-cost-1'`)
		requireOK(t, err)
		got, err := s.Runs(t.Context(), f)
		requireOK(t, err)
		page, err := s.ReadRunList(t.Context(), stateport.RunListFilter{RunFilter: f}, &cutoff, func(stateport.Run) bool { return false })
		requireOK(t, err)
		for _, rows := range [][]stateport.Run{got, page.Runs} {
			if len(rows) != 1 || rows[0].ID != "list-cost-1" || rows[0].DisplayReason != tc.reason {
				t.Fatalf("%s admission: want one run with display reason %q", tc.storage, tc.reason)
			}
		}
	}
}

func TestRetainedHistoryValidatesOnlyAdmissionHashAfterCommit(t *testing.T) {
	for _, list := range []bool{false, true} {
		s, repos := groupListCostStore(t)
		probe := probeQueries(t, s)
		f := stateport.RunFilter{Repositories: repos, Limit: 50}
		if list {
			s.readers, s.auditReaders = s.auditReaders, s.readers
		}
		read := func() {
			if list {
				cutoff := s.options.Clock()
				_, err := s.ReadRunList(t.Context(), stateport.RunListFilter{RunFilter: f}, &cutoff, func(stateport.Run) bool { return false })
				requireOK(t, err)
			} else {
				_, err := s.Runs(t.Context(), f)
				requireOK(t, err)
			}
		}
		read()
		probe.takeQueries()
		_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET revision=revision+1 WHERE sequence=1`)
		requireOK(t, err)
		read()
		checked := 0
		for _, q := range probe.takeQueries() {
			if !strings.Contains(q.text, "typeof(runs.admission) FROM page") {
				continue
			}
			checked += assertWarmInputWidth(t, s, q)
		}
		if checked != 50 {
			t.Fatalf("list=%t: checked %d warm inputs, want 50", list, checked)
		}
	}
}

func assertWarmInputWidth(t *testing.T, s *Store, q probedQuery) int {
	t.Helper()
	rows, err := s.readers.QueryContext(t.Context(), q.text, q.args...)
	requireOK(t, err)
	defer func() { requireOK(t, rows.Close()) }()
	columns, err := rows.Columns()
	requireOK(t, err)
	values := make([]sql.RawBytes, len(columns))
	dest := make([]any, len(values))
	for i := range dest {
		dest[i] = &values[i]
	}
	checked := 0
	for rows.Next() {
		requireOK(t, rows.Scan(dest...))
		if n := len(values[len(values)-3]); n != sha256.Size {
			t.Fatalf("warm read transferred %d admission bytes, want %d", n, sha256.Size)
		}
		checked++
	}
	requireOK(t, rows.Err())
	return checked
}
