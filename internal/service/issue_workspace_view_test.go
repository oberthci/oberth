package service_test

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func workspaceRead(t *testing.T, p *peopleFixture, q apicontract.IssueListArgs) apicontract.IssuePage {
	t.Helper()
	q.Workspace = true
	call, err := p.f.s.Views().Issues.Handler.Prepare(t.Context(), workerCaller(), q)
	page, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	tool, err := p.f.s.Bindings().IssueList.Handler.Prepare(t.Context(), workerCaller(), q)
	fromTool, err := execute(t.Context(), tool, err)
	if err != nil || !reflect.DeepEqual(fromTool, page) {
		t.Fatal("MCP and web workspace differ", fromTool, page, err)
	}
	return page
}

// workspaceSeed returns the parent milestone, child member and unassigned IDs.
func workspaceSeed(t *testing.T, p *peopleFixture) [3]int64 {
	t.Helper()
	registerIssueUpstream(t, p, "other")
	root := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "product", Kind: "milestone", Upstream: "origin"})
	child := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "component", Kind: "milestone", Upstream: "origin", Milestones: []int64{root.ID}})
	one := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "member", Upstream: "origin", Milestones: []int64{child.ID}})
	two := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "complete", Upstream: "origin", Milestones: []int64{root.ID}})
	call, err := p.f.s.PrepareIssueClose(t.Context(), adminCaller(), apicontract.IssueCloseArgs{ID: two.ID})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	free := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "unassigned", Upstream: "origin"})
	createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "private plan", Kind: "milestone", Upstream: "other"})
	createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "private task", Upstream: "other"})
	return [3]int64{root.ID, one.ID, free.ID}
}

func TestIssueWorkspaceProgressFollowsScopeAndDescendants(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := issueUpstreamPeople(t, real)
			ids := workspaceSeed(t, p)
			page := workspaceRead(t, p, apicontract.IssueListArgs{Limit: 1})
			if page.Total != 2 || page.Counts.Open != 2 || page.Counts.Closed != 1 {
				t.Fatal("issue counts include milestones or hidden issues", page)
			}
			if len(page.Issues) != 1 || page.Issues[0].ID != ids[2] || page.NextBefore != ids[2] {
				t.Fatal("issue cursor includes milestones", page)
			}
			checkWorkspaceProgress(t, page.Workspace, ids[0])
			checkWorkspaceSelections(t, p, ids)
		})
	}
}

func checkWorkspaceProgress(t *testing.T, w *apicontract.IssueWorkspace, root int64) {
	t.Helper()
	if w == nil || len(w.Milestones) != 2 || w.Counts.Open != 2 || w.Unassigned.Open != 1 {
		t.Fatal("workspace scope or unassigned counts", w)
	}
	for _, m := range w.Milestones {
		wantClosed := 0
		if m.ID == root {
			wantClosed = 1
		}
		if m.Counts.Open != 1 || m.Counts.Closed != wantClosed || m.Body != "" {
			t.Fatal("progress includes milestones, hidden rows or bodies", m)
		}
	}
}

func checkWorkspaceSelections(t *testing.T, p *peopleFixture, ids [3]int64) {
	t.Helper()
	for _, test := range []struct {
		q    apicontract.IssueListArgs
		ids  []int64
		open int
	}{
		{apicontract.IssueListArgs{Milestone: ids[0]}, []int64{ids[1]}, 2},
		{apicontract.IssueListArgs{Unassigned: true}, []int64{ids[2]}, 2},
		{apicontract.IssueListArgs{Upstreams: []string{}}, nil, 0},
	} {
		page := workspaceRead(t, p, test.q)
		var got []int64
		for _, issue := range page.Issues {
			got = append(got, issue.ID)
		}
		if !slices.Equal(got, test.ids) || page.Total != len(test.ids) || page.Workspace.Counts.Open != test.open {
			t.Fatal("selection or sidebar differs", page)
		}
	}
}

func TestIssueWorkspaceReadsOneMilestoneAndRetainsClosedProgress(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := issueUpstreamPeople(t, real)
			ids := workspaceSeed(t, p)
			q := apicontract.IssueListArgs{WorkspaceMilestone: ids[0], Milestone: ids[0], Limit: 1}
			page := workspaceRead(t, p, q)
			if len(page.Workspace.Milestones) != 1 || page.Workspace.Milestones[0].ID != ids[0] || page.Workspace.Milestones[0].Counts.Open != 1 {
				t.Fatal(page)
			}
			child := page.Issues[0].Milestones
			childPage := workspaceRead(t, p, apicontract.IssueListArgs{WorkspaceMilestone: child[0], Milestone: child[0], Limit: 1})
			if len(childPage.Workspace.Milestones) != 2 || childPage.Workspace.Milestones[0].ID != child[0] || childPage.Workspace.Milestones[1].ID != ids[0] || childPage.Workspace.Milestones[1].Counts != nil {
				t.Fatal("child milestone lost its parent or invented parent counts", childPage)
			}
			closeCall, err := p.f.s.PrepareIssueClose(t.Context(), workerCaller(), apicontract.IssueCloseArgs{ID: ids[0]})
			if _, err = execute(t.Context(), closeCall, err); err != nil {
				t.Fatal(err)
			}
			page = workspaceRead(t, p, q)
			assertClosedMilestoneProgress(t, page)
		})
	}
}

func assertClosedMilestoneProgress(t *testing.T, page apicontract.IssuePage) {
	t.Helper()
	if len(page.Workspace.Milestones) != 1 {
		t.Fatal("closed milestone hidden", page)
	}
	milestone := page.Workspace.Milestones[0]
	if milestone.State != model.IssueClosed || milestone.Counts == nil || milestone.Counts.Open != 1 || milestone.Counts.Closed != 1 || milestone.LastClosedAt == nil {
		t.Fatal("closed milestone lost progress or completion evidence", page)
	}
}

func TestIssueWorkspaceMilestoneNeedsWorkspace(t *testing.T) {
	p := people(t)
	call, err := p.f.s.PrepareIssueList(t.Context(), workerCaller(), apicontract.IssueListArgs{WorkspaceMilestone: 7})
	if err == nil || call != nil || publicerr.Classify(err).Reason() != "Invalid field: workspace_milestone." {
		t.Fatal("a milestone selector without its view was accepted", err)
	}
}
