package service_test

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestMilestoneFilterCountsMatchSelectedLists(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := issueUpstreamPeople(t, real)
			seedFilteredMilestones(t, p)
			for _, priority := range []string{"high,medium", "high", "low"} {
				page := workspaceRead(t, p, apicontract.IssueListArgs{Priority: priority, Repo: repository, Labels: []string{"ready"}, Query: "Needle", Kind: "manual", MilestoneLimit: 50, Limit: 50})
				if len(*page.Milestones) != 50 {
					t.Fatal("milestone inventory lost", len(*page.Milestones))
				}
				selected := workspaceRead(t, p, apicontract.IssueListArgs{Priority: priority, Repo: repository, Labels: []string{"ready"}, Query: "Needle", Kind: "manual", Milestone: (*page.Milestones)[0].ID, MilestoneLimit: 50, Limit: 50})
				if !reflect.DeepEqual(selected.Milestones, page.Milestones) {
					t.Fatal("selected milestone narrowed comparison counts")
				}
				for _, milestone := range *page.Milestones {
					checkFilteredMilestone(t, p, priority, milestone)
				}
			}
		})
	}
}

func seedFilteredMilestones(t *testing.T, p *peopleFixture) {
	t.Helper()
	var root int64
	for i := range 50 {
		q := apicontract.IssueCreateArgs{Title: fmt.Sprintf("Example plan %02d", i), Kind: "milestone", Upstream: "origin"}
		if i == 1 {
			q.Milestones = []int64{root}
		}
		milestone := createWorkspace(t, p, q)
		if i == 0 {
			root = milestone.ID
		}
		priority := []string{"high", "medium", "low"}[i%3]
		issue := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Needle member", Repo: repository, Milestones: []int64{milestone.ID}, Priority: &priority, Labels: []string{"ready"}})
		if i%4 == 0 && i%5 != 0 {
			leaseClaim(t, p, workerCaller(), apicontract.IssueLockArgs{ID: issue.ID})
		}
		if i%5 == 0 {
			call, err := p.f.s.PrepareIssueClose(t.Context(), adminCaller(), apicontract.IssueCloseArgs{ID: issue.ID})
			if _, err = execute(t.Context(), call, err); err != nil {
				t.Fatal(err)
			}
		}
	}
	seedPriorityExclusions(t, p, apicontract.IssueCreateArgs{Title: "Needle member", Repo: repository, Milestones: []int64{root}, Labels: []string{"ready"}})
}

func checkFilteredMilestone(t *testing.T, p *peopleFixture, priority string, milestone apicontract.IssueMilestoneRow) {
	t.Helper()
	q := apicontract.IssueListArgs{Priority: priority, Repo: repository, Labels: []string{"ready"}, Query: "Needle", Kind: "manual", Milestone: milestone.ID, View: "open", Limit: 50}
	page, _ := listIssueIDs(t, p, q)
	if page.Total != milestone.Count || milestone.Done > milestone.Total {
		t.Fatalf("priority=%s milestone=%d: grouped=%d selected=%d", priority, milestone.ID, milestone.Count, page.Total)
	}
}
