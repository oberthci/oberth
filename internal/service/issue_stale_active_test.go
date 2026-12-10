package service_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestIssueWorkspaceStaleActiveScopedReader(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := issueUpstreamPeople(t, real)
			ids := seedStaleActiveWorkspace(t, p)
			checkStaleActiveScopes(t, p, ids)
			checkFreshWorkspace(t, p, ids[0])
			// An omitted zero counter has the same value as an explicit zero.
			assertStaleActiveJSON(t, model.IssueCounts{}, 0)
		})
	}
}

func seedStaleActiveWorkspace(t *testing.T, p *peopleFixture) [3]int64 {
	t.Helper()
	ids := workspaceSeed(t, p)
	for _, id := range []int64{ids[1], ids[2]} {
		call, err := p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: id, WorkStatus: new("active")})
		if _, err = execute(t.Context(), call, err); err != nil {
			t.Fatal(err)
		}
	}
	hidden := createTask(t, p, "other", "hidden")
	call, err := p.f.s.PrepareIssueUpdate(t.Context(), adminCaller(), apicontract.IssueUpdateArgs{ID: hidden.ID, WorkStatus: new("active")})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	p.f.offset.Store(int64(3 * time.Hour))
	return ids
}
func checkStaleActiveScopes(t *testing.T, p *peopleFixture, ids [3]int64) {
	t.Helper()
	for _, q := range []apicontract.IssueListArgs{{Limit: 1}, {Limit: 1, Milestone: ids[0]}, {Limit: 1, Unassigned: true}, {Limit: 1, State: "closed", Stale: true}, {Limit: 1, Upstreams: []string{}}} {
		q.ActiveStaleAfter = "2h"
		page := workspaceRead(t, p, q)
		want := 2
		if q.Upstreams != nil {
			want = 0
		}
		assertStaleActiveJSON(t, page.Workspace.Counts, want)
		selected := want
		if q.Milestone > 0 || q.Unassigned {
			selected = 1
		}
		assertStaleActiveJSON(t, page.Counts, selected)
		if want > 0 {
			assertStaleActiveJSON(t, page.Workspace.Unassigned, 1)
			for _, m := range page.Workspace.Milestones {
				assertStaleActiveJSON(t, *m.Counts, 1)
			}
		}
	}
}
func checkFreshWorkspace(t *testing.T, p *peopleFixture, milestone int64) {
	t.Helper()
	for _, q := range []apicontract.IssueListArgs{{ExcludeStale: true}, {ExcludeStale: true, Stale: true}, {ExcludeStale: true, Milestone: milestone}} {
		q.ActiveStaleAfter = "2h"
		page := workspaceRead(t, p, q)
		if page.Total != 0 || len(page.Issues) != 0 {
			t.Fatal("exclude_stale kept old active rows", page)
		}
		assertStaleActiveJSON(t, page.Workspace.Counts, 2)
	}
}

func assertStaleActiveJSON(t *testing.T, c model.IssueCounts, want int) {
	t.Helper()
	body, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]int
	if err = json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	if n, ok := fields["stale_active"]; n != want || want != 0 && !ok {
		t.Fatalf("stale_active = %d present %v, want %d: %s", n, ok, want, body)
	}
}

func TestIssueLeaseAndStaleSelectorsCompose(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := issueUpstreamPeople(t, real)
			old := createTask(t, p, "origin", "old leased todo")
			createTask(t, p, "origin", "old idle todo")
			p.f.offset.Store(int64(3 * time.Hour))
			fresh := createTask(t, p, "origin", "fresh leased todo")
			for _, issue := range []model.Issue{old, fresh} {
				leaseClaim(t, p, workerCaller(), apicontract.IssueLockArgs{ID: issue.ID, Agent: "lane", Host: "node"})
			}
			for _, tc := range []struct {
				working, stale, exclude bool
				total                   int
			}{
				{working: true, total: 2},
				{working: true, exclude: true, total: 1},
				{working: true, stale: true, total: 1},
				{working: true, stale: true, exclude: true},
				{exclude: true, total: 1},
				{stale: true, total: 2},
			} {
				q := apicontract.IssueListArgs{Working: tc.working, Stale: tc.stale, ExcludeStale: tc.exclude, StaleAfter: "1h", Limit: 1}
				page := workspaceRead(t, p, q)
				if !slices.Equal([]int{page.Total, page.Counts.Open, page.Counts.Todo, page.Counts.Working, page.Counts.Stale, page.Counts.StaleActive}, []int{tc.total, 3, 3, 2, 2, 0}) {
					t.Fatal("lease/stale selection changed rows or whole-scope counts", tc, page)
				}
				if tc.total == 1 && (len(page.Issues) != 1 || page.Issues[0].ID != map[bool]int64{true: old.ID, false: fresh.ID}[tc.stale]) {
					t.Fatal("lease/stale intersection selected the wrong issue", tc, page)
				}
			}
		})
	}
}
