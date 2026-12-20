package store

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

// TestRecentRunsWalksTheHistoryIndex pins the cost of the repository strip:
// the named repositories are looked up by name, each one's newest runs come
// from a bounded walk of run_history, and each run row by its key, so no plan
// step scans the run history.
func TestRecentRunsWalksTheHistoryIndex(t *testing.T) {
	s := testStore(t)
	plan := boundQueryPlan(t, s, recentRunsQuery, []any{encode([]string{"origin/team/repo", "origin/team/other"}), stateport.RecentRunLimit})
	for _, step := range strings.Split(plan, "\n") {
		if strings.HasPrefix(step, "SCAN runs") || strings.HasPrefix(step, "SCAN recent") {
			t.Fatal("the strip scans run history:\n" + plan)
		}
	}
	if strings.Contains(plan, "USE TEMP B-TREE FOR ORDER BY") {
		t.Fatal("the strip sorts the selected history:\n" + plan)
	}
	for _, wanted := range []string{"SEARCH repositories USING COVERING INDEX", "SEARCH recent USING COVERING INDEX run_history",
		"SEARCH runs USING INTEGER PRIMARY KEY", "SCAN jsonb_each VIRTUAL TABLE INDEX"} {
		if !strings.Contains(plan, wanted) {
			t.Fatalf("the strip plan lacks %q:\n%s", wanted, plan)
		}
	}
}

func TestRecentRunsReadsHistoricalCredentialReasons(t *testing.T) {
	s := testStore(t)
	r, _ := accepted(t, s, "saved-pass")
	// The admitted reason takes precedence over the saved summary. The first
	// entry is empty, the second has an escaped key and the last comes too late.
	const plan = `{"plan":{"entries":[{}, {"credential\u005freason":"first"}, {"\u0063redential_reason":"last"}]}}`
	for _, body := range []string{"?", "CAST(? AS BLOB)", "jsonb(?)"} {
		_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET status='passed',admission=`+body+` WHERE id=?`, plan, r.ID)
		requireOK(t, err)
		got, err := s.RecentRuns(t.Context(), []string{r.Repo}, 1)
		requireOK(t, err)
		if len(got[r.Repo]) != 1 || got[r.Repo][0].DisplayReason != "first" {
			t.Fatalf("%s lost the first qualified entry: %+v", body, got)
		}
	}
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET admission='{' WHERE id=?`, r.ID)
	requireOK(t, err)
	if _, err := s.RecentRuns(t.Context(), []string{r.Repo}, 1); err == nil {
		t.Fatal("malformed admission accepted")
	}
}
