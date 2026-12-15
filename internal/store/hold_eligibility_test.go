package store

import (
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestHoldEligibilityPreservesNativeBindingsAndWindow(t *testing.T) {
	s := testStore(t)
	r, _ := accepted(t, s, "seed")
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET origin='{}'`)
	requireOK(t, err)
	recent := r.CreatedAt.Format(time.RFC3339Nano)
	old := r.CreatedAt.Add(-48 * time.Hour).Format(time.RFC3339Nano)
	for _, row := range []struct{ id, origin, status, finish string }{
		{"ordinary", `{"assist_requested":true,"workflow_uid":"ordinary-native"}`, "failed", recent},
		{"resume", `{"assist_requested":true,"resumed_from":"prior","resume_uid":"resume-native"}`, "failed", recent},
		{"unarmed", `{"workflow_uid":"unarmed-native"}`, "failed", recent},
		{"no-binding", `{"assist_requested":true}`, "failed", recent},
		{"bad-resume", `{"assist_requested":true,"resumed_from":"prior","workflow_uid":"stale-native"}`, "failed", recent},
		{"old-active", `{"assist_requested":true,"workflow_uid":"active-native"}`, "running", old},
		{"old-ended", `{"assist_requested":true,"workflow_uid":"ended-native"}`, "failed", old},
	} {
		_, err = s.writer.ExecContext(t.Context(), `INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,step_count,steps_planned_exact,steps_pending)
SELECT ?,repo_id,ref,?,release,?,json_set(summary,'$.id',?,'$.status',?,'$.finished_at',?),step_count,steps_planned_exact,steps_pending FROM runs WHERE id='seed'`, row.id, row.status, row.origin, row.id, row.status, row.finish)
		requireOK(t, err)
	}
	f := stateport.RunFilter{HoldCandidatesOnly: true, HoldFinishedSince: &r.CreatedAt, Repositories: []string{r.Repo}, Limit: 1}
	var ids []string
	for {
		rows, err := s.Runs(t.Context(), f)
		requireOK(t, err)
		if len(rows) == 0 {
			break
		}
		ids = append(ids, rows[0].ID)
		f.Cursor = rows[0].ID
	}
	if !slices.Equal(ids, []string{"old-active", "resume", "ordinary"}) {
		t.Fatal("eligibility/window/cursor changed", ids)
	}
	f.Cursor = ""
	groups, err := s.RunCountGroups(t.Context(), f)
	requireOK(t, err)
	total := 0
	for _, g := range groups {
		total += g.Count
	}
	if total != 3 {
		t.Fatal("candidate groups", groups)
	}
	f.Query = "resume"
	assertHoldCandidateIDs(t, s, f, []string{"resume"})
	f.Query = ""
	f.Repositories = []string{"hidden/team/repo"}
	assertHoldCandidateIDs(t, s, f, nil)
	rows, err := s.Runs(t.Context(), stateport.RunFilter{Limit: 10})
	requireOK(t, err)
	if len(rows) != 8 {
		t.Fatal("eligibility leaked into normal history", len(rows))
	}
}
