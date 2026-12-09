package store

import (
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestRunWindowCountsAndListUseExistingScopeIndex(t *testing.T) {
	s := testStore(t)
	r, _ := accepted(t, s, "window-run")
	accepted(t, s, "window-run-two")
	accepted(t, s, "old-recently-started")
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.created_at',?,'$.started_at',?) WHERE id=?`, r.CreatedAt.Add(-48*time.Hour).Format(timestampFormat), r.CreatedAt.Format(timestampFormat), "old-recently-started")
	requireOK(t, err)
	since := r.CreatedAt.Add(-time.Hour)
	f := stateport.RunFilter{Since: since, Until: new(r.CreatedAt.Add(24 * time.Hour)), Limit: 1, Repositories: []string{r.Repo}}
	groups, err := s.RunCountGroups(t.Context(), f)
	requireOK(t, err)
	if len(groups) != 1 || groups[0].Repo != r.Repo || groups[0].Count != 2 {
		t.Fatal(groups)
	}
	f.Since = r.CreatedAt.Add(time.Hour)
	groups, err = s.RunCountGroups(t.Context(), f)
	requireOK(t, err)
	if len(groups) != 0 {
		t.Fatal("old run included", groups)
	}
	rows, err := s.Runs(t.Context(), f)
	requireOK(t, err)
	if len(rows) != 0 {
		t.Fatal("list and counts disagree", rows)
	}
	f.Since = since
	for _, query := range []func(stateport.RunFilter) (string, []any){runCountGroupsQuery, func(f stateport.RunFilter) (string, []any) { return runListQuery(f, 0) }} {
		sql, args := query(f)
		plans, err := s.readers.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+sql, args...)
		requireOK(t, err)
		var details []string
		for plans.Next() {
			var id, parent, unused int
			var detail string
			requireOK(t, plans.Scan(&id, &parent, &unused, &detail))
			details = append(details, detail)
		}
		requireOK(t, plans.Err())
		requireOK(t, plans.Close())
		plan := strings.Join(details, "\n")
		t.Log(plan)
		if !strings.Contains(plan, "SEARCH runs USING INDEX run_history (repo_id=?)") {
			t.Fatal("window must use the existing authorized repository seek", plan)
		}
	}
	f.Repositories = []string{}
	groups, err = s.RunCountGroups(t.Context(), f)
	requireOK(t, err)
	if len(groups) != 0 {
		t.Fatal("empty scope broadened", groups)
	}
}
