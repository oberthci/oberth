package store

import (
	"encoding/json"
	"testing"
)

func TestRepositoryPageUsesCompactExportFacts(t *testing.T) {
	s, repos := repositoryListCostFixture(t, 861)
	setDistinctRunExports(t, s, 19, 2400)
	s = reopenRunExportFixture(t, s)
	f := repositoryListCostFilter(repos)
	page, args := runListSelection(f, 0)
	want := differentialHistory(t, s, runHistoryQuery(page, false), args)
	_, err := s.writer.ExecContext(t.Context(), `ALTER TABLE payloads RENAME TO measured_payloads;
 CREATE VIEW payloads AS SELECT digest,oberth_test_first_export(value) AS value FROM measured_payloads;`)
	requireOK(t, err)
	for range 2 {
		firstRunExportBytes.Store(0)
		got, err := s.Runs(t.Context(), f)
		requireOK(t, err)
		if n := firstRunExportBytes.Load(); n != 0 {
			t.Errorf("repository page read %d export payload bytes", n)
		}
		a, err := json.Marshal(got)
		requireOK(t, err)
		b, err := json.Marshal(want)
		requireOK(t, err)
		if string(a) != string(b) {
			t.Fatal("compact repository projection changed answers")
		}
		if len(got) != 19 {
			t.Fatal("incomplete repository page", len(got))
		}
		commitListNoise(t, s)
	}
}
