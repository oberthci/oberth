package service_test

import (
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestPriorityToggleCountsMatchCandidateLists(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := issueUpstreamPeople(t, real)
			root := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Example plan", Kind: "milestone", Upstream: "origin"})
			base := apicontract.IssueCreateArgs{Title: "Needle task", Repo: repository, Milestones: []int64{root.ID}, Labels: []string{"ready"}}
			seedToggleCounts(t, p, base)
			seedPriorityExclusions(t, p, base)
			for _, view := range []string{"all", "review", "closed"} {
				for _, priority := range []string{"high,medium", "low", "high,medium,low"} {
					q := apicontract.IssueListArgs{Workspace: true, Repo: repository, Milestone: root.ID, Label: "ready", Query: "needle", Kind: "manual", Priority: priority, View: view, Limit: 1}
					page := workspaceRead(t, p, q)
					checkToggleCounts(t, p, q, page)
					if view == "all" && page.Counts.Low != 14 {
						t.Fatalf("Low must offer 14 matching issues: %+v", page.Counts)
					}
				}
			}
		})
	}
}

func seedToggleCounts(t *testing.T, p *peopleFixture, base apicontract.IssueCreateArgs) {
	t.Helper()
	for _, priority := range []string{"high", "medium", "low"} {
		for i := range 14 {
			q := base
			q.Priority = &priority
			issue := createWorkspace(t, p, q)
			if i == 0 {
				call, err := p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: issue.ID, WorkStatus: new("review")})
				if _, err = execute(t.Context(), call, err); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

func checkToggleCounts(t *testing.T, p *peopleFixture, q apicontract.IssueListArgs, page apicontract.IssuePage) {
	t.Helper()
	for _, candidate := range []string{"high", "medium", "low"} {
		q.Workspace, q.Priority = false, candidate
		selected, _ := listIssueIDs(t, p, q)
		got := map[string]int{"high": page.Counts.High, "medium": page.Counts.Medium, "low": page.Counts.Low}[candidate]
		if got != selected.Total {
			t.Fatalf("view=%s counts=%+v candidate=%s: toggle=%d selected=%d", q.View, page.Counts, candidate, got, selected.Total)
		}
	}
}
