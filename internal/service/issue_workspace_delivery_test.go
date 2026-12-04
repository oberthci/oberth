package service_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

type workspaceDeliveryStore struct{ service.IssueStore }

func (s workspaceDeliveryStore) IssueDeliveries(_ context.Context, branches []stateport.IssueBranch) (map[stateport.IssueBranch]string, error) {
	out := map[stateport.IssueBranch]string{}
	for _, b := range branches {
		switch b.Ref {
		case "refs/heads/landed":
			out[b] = "landed"
		case "refs/heads/released":
			out[b] = "released"
		default:
			out[b] = "none"
		}
	}
	return out, nil
}

func TestIssueWorkspaceDeliveryAcrossPages(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := issueUpstreamPeople(t, real)
			p.f.c.People.Issues = workspaceDeliveryStore{p.f.c.People.Issues}
			p.f.restart(t)
			root := seedWorkspaceDeliveries(t, p)
			page := workspaceRead(t, p, apicontract.IssueListViewArgs{IssueListArgs: apicontract.IssueListArgs{Milestone: root.ID, Limit: 1}})
			want := model.IssueCounts{Open: 204, Closed: 1, Todo: 68, Landed: 68, Released: 68}
			if page.Counts != want || page.Total != 204 || page.Finished.Count != 136 || page.Finished.OldestAt == nil {
				t.Fatal(page)
			}
			for _, m := range page.Workspace.Milestones {
				if m.Counts != want {
					t.Fatal("milestone progress differs", m)
				}
			}
			checkWorkspaceDeliveryPages(t, p, root.ID)
		})
	}
}

func checkWorkspaceDeliveryPages(t *testing.T, p *peopleFixture, milestone int64) {
	t.Helper()
	q := apicontract.IssueListViewArgs{IssueListArgs: apicontract.IssueListArgs{Milestone: milestone, WorkStatus: "landed", Limit: 1}}
	first := workspaceRead(t, p, q)
	if first.Total != 68 || first.Issues[0].Delivery != "landed" || first.NextBefore == 0 {
		t.Fatal(first)
	}
	q.Before = first.NextBefore
	second := workspaceRead(t, p, q)
	if second.Offset != 1 || second.NextAfter == 0 || second.Issues[0].ID >= first.Issues[0].ID {
		t.Fatal(second)
	}
	q.Before, q.After = 0, second.NextAfter
	back := workspaceRead(t, p, q)
	if back.Offset != 0 || back.Issues[0].ID != first.Issues[0].ID {
		t.Fatal(back)
	}
	checkEmptyWorkspaceDelivery(t, p, q, first.Issues[0].ID)
}

func seedWorkspaceDeliveries(t *testing.T, p *peopleFixture) model.Issue {
	t.Helper()
	root := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Root", Kind: "milestone", Upstream: "origin"})
	child := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Child", Kind: "milestone", Upstream: "origin", Milestone: &root.ID})
	var first model.Issue
	for i := range 205 {
		v, err := p.f.c.People.Issues.CreateIssue(t.Context(), stateport.Action{Actor: "worker"}, model.Issue{Title: fmt.Sprintf("Task %d", i), Kind: model.IssueManual, Upstream: "origin", Repo: repository, Branch: []string{"landed", "released", "todo"}[i%3], Milestone: &child.ID})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = v
		}
	}
	closeCall, err := p.f.s.PrepareIssueClose(t.Context(), adminCaller(), apicontract.IssueCloseArgs{ID: first.ID})
	if _, err = execute(t.Context(), closeCall, err); err != nil {
		t.Fatal(err)
	}
	return root
}

func checkEmptyWorkspaceDelivery(t *testing.T, p *peopleFixture, q apicontract.IssueListViewArgs, firstID int64) {
	t.Helper()
	q.After = firstID + 1000
	empty := workspaceRead(t, p, q)
	if len(empty.Issues) != 0 || empty.Total != 68 || empty.Offset != 0 {
		t.Fatal(empty)
	}
	q.After, q.WorkStatus = 0, "todo"
	todo := workspaceRead(t, p, q)
	if todo.Total != 68 || todo.Issues[0].Delivery != "none" {
		t.Fatal(todo)
	}
	q.WorkStatus, q.Unassigned = "", true
	none := workspaceRead(t, p, q)
	if none.Total != 0 {
		t.Fatal(none)
	}
}
