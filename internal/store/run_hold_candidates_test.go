package store

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestRunningHoldWindowKeepsStatusSeek(t *testing.T) {
	cutoff := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	f := stateport.RunFilter{Active: true, Repositories: []string{"origin/team/repo"}, Limit: 10}
	list, listArgs := runListQuery(f, 0)
	count, countArgs := runCountGroupsQuery(f)
	f.HoldFinishedSince = &cutoff
	windowList, windowListArgs := runListQuery(f, 0)
	windowCount, windowCountArgs := runCountGroupsQuery(f)
	if list != windowList || count != windowCount || !reflect.DeepEqual(listArgs, windowListArgs) || !reflect.DeepEqual(countArgs, windowCountArgs) {
		t.Fatal("an active read must retain its ordinary status seek")
	}
}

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
	assertHoldCandidateIDs(t, s, f, []string{want[0]})
	f.Cursor = want[0]
	assertHoldCandidateIDs(t, s, f, nil)
	f.Cursor, f.CurrentRefs = "", true
	assertHoldCandidateIDs(t, s, f, nil)
	newer := stateport.RunFilter{Repositories: f.Repositories, HoldFinishedSince: &cutoff, Cursor: "closed-live", Newer: true, Limit: 2}
	assertHoldCandidateIDs(t, s, newer, []string{"unknown-finish", "active-old-finish"})
	newer.Limit = 1
	assertHoldCandidateIDs(t, s, newer, []string{"active-old-finish"})
	newer.Latest, newer.Limit = true, 2
	assertHoldCandidateIDs(t, s, newer, []string{"unknown-finish"})
	assertHoldCandidateIDs(t, s, stateport.RunFilter{Repositories: f.Repositories, Limit: 10},
		[]string{"old-history", "past-window", "unknown-finish", "active-old-finish", "closed-live", "unpicked", "long-run"})
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,step_count,steps_planned_exact,steps_pending)
SELECT 'other-ref',repo_id,'refs/heads/other','running',release,'{}',json_set(summary,'$.id','other-ref','$.status','running','$.ref','refs/heads/other','$.finished_at',NULL),step_count,steps_planned_exact,steps_pending FROM runs WHERE id='long-run'`)
	requireOK(t, err)
	f.CurrentRefs, f.Limit = false, 10
	assertHoldCandidateIDs(t, s, f, []string{"other-ref", "unknown-finish"})
	f.Cursor = "other-ref"
	assertHoldCandidateIDs(t, s, f, []string{"unknown-finish"})
}

func assertHoldCandidateIDs(t *testing.T, s *Store, f stateport.RunFilter, want []string) {
	t.Helper()
	rows, err := s.Runs(t.Context(), f)
	requireOK(t, err)
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	if !slices.Equal(ids, want) {
		t.Fatal("candidate order or membership changed", ids, want)
	}
}
