package store

import (
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestHoldCandidatesKeepSequencePagingAndLatest(t *testing.T) {
	s := testStore(t)
	r, _ := accepted(t, s, "long-run")
	cutoff := r.CreatedAt
	old := cutoff.Add(-48 * time.Hour).Format(time.RFC3339Nano)
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET status='failed',summary=json_set(summary,'$.status','failed','$.created_at',?,'$.finished_at',?)`, old, cutoff.Format(time.RFC3339Nano))
	requireOK(t, err)
	for _, row := range []struct{ id, status, finish string }{
		{"unpicked", "running", ""},
		{"closed-live", "failed", cutoff.Format(time.RFC3339Nano)},
		{"active-old-finish", "running", old},
		{"unknown-finish", "cancelled", ""},
		{"past-window", "failed", cutoff.Add(-time.Nanosecond).Format(time.RFC3339Nano)},
		{"old-history", "passed", old},
	} {
		_, err := s.writer.ExecContext(t.Context(), `INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,step_count,steps_planned_exact,steps_pending)
SELECT ?,repo_id,ref,?,release,'{}',json_set(summary,'$.id',?,'$.status',?,'$.finished_at',nullif(?,'')),step_count,steps_planned_exact,steps_pending FROM runs WHERE id='long-run'`, row.id, row.status, row.id, row.status, row.finish)
		requireOK(t, err)
	}
	f := stateport.RunFilter{HoldFinishedSince: &cutoff, Repositories: []string{r.Repo}, Limit: 2}
	var ids []string
	for {
		page, err := s.Runs(t.Context(), f)
		requireOK(t, err)
		for _, row := range page {
			ids = append(ids, row.ID)
		}
		if len(page) < f.Limit {
			break
		}
		f.Cursor = page[len(page)-1].ID
	}
	want := []string{"unknown-finish", "active-old-finish", "closed-live", "unpicked", "long-run"}
	if !slices.Equal(ids, want) {
		t.Fatal("candidate pagination changed", ids, want)
	}
	f.Cursor, f.Latest = "", true
	rows, err := s.Runs(t.Context(), f)
	requireOK(t, err)
	if len(rows) != 1 || rows[0].ID != want[0] {
		t.Fatal("latest must apply inside the hold window", rows)
	}
	f.Cursor = rows[0].ID
	rows, err = s.Runs(t.Context(), f)
	requireOK(t, err)
	if len(rows) != 0 {
		t.Fatal("cursor replaced the latest candidate with an older run", rows)
	}
	f.Cursor, f.CurrentRefs = "", true
	rows, err = s.Runs(t.Context(), f)
	requireOK(t, err)
	if len(rows) != 0 {
		t.Fatal("current refs must retain the latest received/history selection", rows)
	}
	rows, err = s.Runs(t.Context(), stateport.RunFilter{Repositories: f.Repositories, Limit: 10})
	requireOK(t, err)
	if len(rows) != 7 || rows[0].ID != "old-history" {
		t.Fatal("candidate window contaminated ordinary history", rows)
	}
}
