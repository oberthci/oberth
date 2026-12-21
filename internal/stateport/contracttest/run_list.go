package contracttest

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func checkRunListFacets(t *testing.T, f RunFixture) {
	t.Helper()
	main, other, hidden := "origin/team/repo", "origin/team/other", "origin/team/hidden"
	f.Repository(t, other)
	f.Repository(t, hidden)
	failed := acceptOneRun(t, f, RunCase{ID: "older-failure", Ref: "refs/heads/copper"})
	passed := acceptOneRun(t, f, RunCase{ID: "newer-pass", Repo: other, Ref: "refs/heads/copper-review", Actor: "maker"})
	running := acceptOneRun(t, f, RunCase{ID: "next-running", Ref: "refs/heads/bronze", Actor: "maker"})
	held := acceptOneRun(t, f, RunCase{ID: "latest-held", Ref: "refs/heads/bronze"})
	acceptOneRun(t, f, RunCase{ID: "hidden-row", Repo: hidden})
	for _, finish := range []struct {
		run    stateport.Run
		status stepmodel.RunStatus
	}{
		{failed, stepmodel.RunFailed}, {passed, stepmodel.RunPassed},
	} {
		mustRun(t, f.Port.Finish(t.Context(), stateport.Action{Actor: finish.run.Origin.Actor}, stateport.RunUpdate{
			ID: finish.run.ID, Revision: finish.run.Revision, Status: finish.status, Detail: "Invented message",
		}))
	}

	cases := []struct {
		name, view, branch, agent, query string
		repos                            []string
		ids                              []string
	}{
		{name: "all", ids: []string{held.ID, running.ID, passed.ID, failed.ID}},
		{name: "running", view: "running", ids: []string{running.ID}},
		{name: "held", view: "held", ids: []string{held.ID}},
		{name: "failed today", view: "failed-today", ids: []string{failed.ID}},
		{name: "passed today", view: "passed-today", ids: []string{passed.ID}},
		{name: "repositories", repos: []string{main, other}, ids: []string{held.ID, running.ID, passed.ID, failed.ID}},
		{name: "branch", branch: "COPPER", ids: []string{passed.ID, failed.ID}},
		{name: "agent", agent: "maker", ids: []string{running.ID, passed.ID}},
		{name: "query", query: "copper origin aaaa", ids: []string{passed.ID, failed.ID}},
		{name: "combined", view: "passed-today", branch: "cop", agent: "maker", query: "copper aaaa", repos: []string{other}, ids: []string{passed.ID}},
	}
	base := stateport.RunListFilter{RunFilter: stateport.RunFilter{Repositories: []string{main, other}, Limit: 50}, TodaySince: failed.CreatedAt.Add(-time.Hour)}
	read := func(q stateport.RunListFilter) stateport.RunListPage {
		p, err := f.Port.ReadRunList(t.Context(), q, nil, func(v stateport.Run) bool { return v.ID == held.ID })
		mustRun(t, err)
		return p
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := base
			q.View, q.Branch, q.Agent, q.Words, q.SelectedRepos = tc.view, tc.branch, tc.agent, tc.query, tc.repos
			p := read(q)
			if !slices.Equal(runListIDs(p), tc.ids) || p.Total != len(tc.ids) {
				t.Fatal("wrong run slice or total", runListIDs(p), tc.ids, p.Total)
			}
		})
	}
	checkRunListTodayCounts(t, base, read)
	checkRunListFacetIndependence(t, base, read, [2]string{main, other})
	checkRunListFacetPages(t, base, read, [4]stateport.Run{held, running, passed, failed})
}

func checkRunListFacetIndependence(t *testing.T, base stateport.RunListFilter, read func(stateport.RunListFilter) stateport.RunListPage, repos [2]string) {
	t.Helper()
	q := base
	q.View, q.SelectedRepos = "held", repos[1:]
	page := read(q)
	if page.Total != 0 || page.Counts.Repositories[repos[0]] != 1 || page.Counts.Views["all"] != 1 || page.Counts.Views["passed-today"] != 1 {
		t.Fatal("a run facet filtered itself", page.Counts)
	}
}

func checkRunListFacetPages(t *testing.T, base stateport.RunListFilter, read func(stateport.RunListFilter) stateport.RunListPage, rows [4]stateport.Run) {
	t.Helper()
	held, running, passed, failed := rows[0], rows[1], rows[2], rows[3]
	q := base
	q.Limit = 2
	first := read(q)
	q.Cursor = running.ID
	older := read(q)
	q.Cursor, q.Newer = passed.ID, true
	newer := read(q)
	if !slices.Equal(runListIDs(first), []string{held.ID, running.ID}) ||
		!slices.Equal(runListIDs(older), []string{passed.ID, failed.ID}) ||
		!slices.Equal(runListIDs(newer), runListIDs(first)) || older.Offset != 2 || older.Total != 4 {
		t.Fatal("run paging changed selection", runListIDs(first), runListIDs(older), runListIDs(newer))
	}
	q = base
	q.View = "failed-today"
	q.TodaySince = failed.CreatedAt.AddDate(1, 0, 0)
	if p := read(q); p.Total != 0 || p.Counts.Views["failed-today"] != 0 {
		t.Fatal("today filter used the wrong cutoff", p)
	}
}

func runListIDs(page stateport.RunListPage) []string {
	ids := []string{}
	for _, r := range page.Runs {
		ids = append(ids, r.ID)
	}
	return ids
}

func checkRunListPatchingActor(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	q := cycleIntent(r, "build", 1)
	r = writeCycle(t, f, "first-operator", q)
	filter := stateport.RunListFilter{RunFilter: stateport.RunFilter{Limit: 50}, Agent: "patcher"}
	read := func() stateport.RunListPage {
		page, err := f.Port.ReadRunList(t.Context(), filter, nil, func(stateport.Run) bool { return false })
		mustRun(t, err)
		return page
	}
	if page := read(); page.Total != 0 {
		t.Fatal("patch actor appeared before any patch", page)
	}
	q.Argv, q.TimeoutS, q.Cycle.Operation = nil, 0, "checkpoint"
	q.Cycle.BeforeDigest, q.Cycle.AfterDigest = strings.Repeat("a", 64), strings.Repeat("b", 64)
	q.Cycle.Patch = &model.AssistPatch{State: "sealed", Digest: strings.Repeat("c", 64), Files: []string{"fixture.txt"}}
	writeCycle(t, f, "patcher", q)
	r = writeCycle(t, f, "observer", cycleResult(q, "passed"))
	mustRun(t, f.Port.Finish(t.Context(), stateport.Action{Actor: "observer"},
		stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	if page := read(); page.Total != 1 || !page.Runs[0].Patched || !slices.Contains(page.Suggestions.Agents, "patcher") {
		t.Fatal("sealed patch did not identify its actor and pass", page)
	}
	filter.Agent = "first-operator"
	if page := read(); page.Total != 0 {
		t.Fatal("first operator was incorrectly credited for the patch", page)
	}
}

func checkRunListHoldScope(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	acceptOneRun(t, f, RunCase{ID: "unbound-list-run"})
	cutoff := r.CreatedAt.Add(-time.Hour)
	filter := stateport.RunListFilter{RunFilter: stateport.RunFilter{Limit: 50}}
	observer := func(stateport.Run) bool { return true }
	check := func() {
		want, err := f.Port.ReadRunList(t.Context(), filter, nil, stateport.RunListHoldObserver(&cutoff, observer))
		mustRun(t, err)
		got, err := f.Port.ReadRunList(t.Context(), filter, &cutoff, observer)
		mustRun(t, err)
		a, _ := json.Marshal(got)
		b, _ := json.Marshal(want)
		if !bytes.Equal(a, b) {
			t.Fatalf("hold scope changed answer: got %s want %s", a, b)
		}
	}
	check()
	mustRun(t, f.Port.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	check() // Recent terminal runs can still own native holds.
	cutoff = r.CreatedAt.Add(time.Hour)
	check() // An expired terminal run is outside the observation window.
}

func checkRunListTodayCounts(t *testing.T, base stateport.RunListFilter, read func(stateport.RunListFilter) stateport.RunListPage) {
	t.Helper()
	for _, since := range []time.Time{{}, base.TodaySince.Add(48 * time.Hour)} {
		q := base
		q.TodaySince = since
		page := read(q)
		if page.Total != 4 || page.Counts.Views["running"] != 1 || page.Counts.Views["held"] != 1 {
			t.Fatalf("Today count request changed history: %+v", page)
		}
		for _, key := range []string{"failed-today", "passed-today"} {
			count, present := page.Counts.Views[key]
			if present == since.IsZero() || count != 0 {
				t.Errorf("%s: presence=%t count=%d, start=%v", key, present, count, since)
			}
		}
	}
}
