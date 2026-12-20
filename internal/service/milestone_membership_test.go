package service_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestMCPMultipleMilestonesAndClientEdits(t *testing.T) {
	p := people(t)
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(milestoneHTTPCaller(false)))
	one := milestoneMCPResult(t, server, "issue_create", `{"title":"Phase one","body":"Intent","kind":"milestone"}`)
	two := milestoneMCPResult(t, server, "issue_create", `{"title":"Phase two","body":"Intent","kind":"milestone"}`)
	issue := milestoneMCPResult(t, server, "issue_create", fmt.Sprintf(`{"title":"Shared work","body":"Description","milestones":[%d,%d]}`, one.ID, two.ID))
	if !slices.Equal(issue.Issue.Milestones, []int64{one.ID, two.ID}) {
		t.Fatal(issue)
	}
	remote := milestoneCLIClient(t, p, server)
	var changed apicontract.IssueResult
	if err := remote.Invoke(t.Context(), "issue_update", apicontract.IssueUpdateArgs{ID: issue.ID, RemoveMilestones: []int64{one.ID}}, &changed); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(changed.Issue.Milestones, []int64{two.ID}) {
		t.Fatal(changed)
	}
	changed = milestoneMCPResult(t, server, "issue_update", fmt.Sprintf(`{"id":%d,"add_milestones":[%d]}`, issue.ID, one.ID))
	got := readMCPMilestoneIssue(t, server, issue.ID)
	if !slices.Equal(got.Milestones, []int64{one.ID, two.ID}) {
		t.Fatal(got)
	}
	var page apicontract.IssuePage
	raw := scopeMCPBody(t, scopedMCPRequest(server, "issue_list", fmt.Sprintf(`{"milestones":[%d,%d],"workspace":true}`, one.ID, two.ID)))
	if err := json.Unmarshal([]byte(raw), &page); err != nil {
		t.Fatal(err)
	}
	assertMultipleMilestoneWire(t, page, got.Milestones)
	if err := remote.Invoke(t.Context(), "issue_update", apicontract.IssueUpdateArgs{ID: issue.ID, Milestones: []int64{}}, &changed); err != nil {
		t.Fatal(err)
	}
	if len(readMCPMilestoneIssue(t, server, issue.ID).Milestones) != 0 {
		t.Fatal("typed client lost empty replacement")
	}
	checkRemovedMilestoneInputs(t, server, issue.ID, one.ID)
}

func TestMilestonePanelHTTPAndMCPCursors(t *testing.T) {
	p := people(t)
	seedHTTPMilestones(t, p)
	createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Issue unaffected by panel search", Upstream: "origin"})
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(milestoneHTTPCaller(false)))
	var first apicontract.IssuePage
	raw := scopeMCPBody(t, scopedMCPRequest(server, "issue_list", `{"workspace":true,"milestone_query":"PANEL","milestone_limit":2}`))
	if err := json.Unmarshal([]byte(raw), &first); err != nil {
		t.Fatal(err)
	}
	w := *first.Milestones
	if first.Total != 1 || *first.MilestonesTotal != 5 || len(w) != 2 || first.MilestoneNextBefore == 0 || first.MilestoneNextAfter != 0 {
		t.Fatal(first)
	}
	next := readUpstreamIssuePage(t, p, milestoneHTTPCaller(false), fmt.Sprintf("&workspace=true&milestone_query=PANEL&milestone_limit=2&milestone_before=%d", first.MilestoneNextBefore))
	checkPanelHTTPOlder(t, first, next)
	back := workspaceRead(t, p, apicontract.IssueListArgs{MilestoneQuery: "PANEL", MilestoneLimit: 2, MilestoneAfter: next.MilestoneNextAfter})
	if *back.MilestonesOffset != 0 || (*back.Milestones)[0].ID != w[0].ID {
		t.Fatal(back)
	}

}

func checkRemovedMilestoneInputs(t *testing.T, server *api.Server, issueID, milestoneID int64) {
	t.Helper()
	for _, tool := range []string{"issue_create", "issue_update"} {
		args := fmt.Sprintf(`{"id":%d,"milestone":%d}`, issueID, milestoneID)
		if tool == "issue_create" {
			args = fmt.Sprintf(`{"title":"Refused","body":"Description","milestone":%d}`, milestoneID)
		}
		raw := scopeMCPBody(t, scopedMCPRequest(server, tool, args))
		var problem map[string]any
		if err := json.Unmarshal([]byte(raw), &problem); err != nil || problem["reason"] != "A JSON field is unknown." {
			t.Fatal("removed field accepted", tool, raw, err)
		}
	}
}

func seedHTTPMilestones(t *testing.T, p *peopleFixture) {
	t.Helper()
	for i := range 5 {
		createWorkspace(t, p, apicontract.IssueCreateArgs{Title: fmt.Sprintf("Panel phase %d", i), Kind: "milestone", Upstream: "origin", Due: new(fmt.Sprintf("2027-01-%02d", i+1))})
	}
}

func TestMilestonePanelQueryAndBounds(t *testing.T) {
	p := people(t)
	createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Unrelated grouping", ShortTitle: "Compact phrase", Kind: "milestone", Upstream: "origin"})
	short := workspaceRead(t, p, apicontract.IssueListArgs{MilestoneQuery: "compact PHRASE"})
	if short.Workspace.Total != 1 || short.Workspace.Milestones[0].ShortTitle != "Compact phrase" {
		t.Fatal(short)
	}
	for _, f := range []apicontract.IssueListArgs{{MilestoneState: "invalid"}, {MilestoneLimit: 51}, {MilestoneBefore: 1, MilestoneAfter: 2}, {MilestoneBefore: -1}} {
		if call, err := p.f.s.PrepareIssueList(t.Context(), workerCaller(), f); err == nil || call != nil {
			t.Fatal("invalid panel input accepted", f)
		}
	}
}

func checkPanelHTTPOlder(t *testing.T, first, next apicontract.IssuePage) {
	t.Helper()
	if next.Total != 1 || *next.MilestonesOffset != 2 || (*next.Milestones)[0].ID == (*first.Milestones)[0].ID || next.MilestoneNextAfter == 0 {
		t.Fatal(next)
	}
}

func TestMilestonePanelStateAndStatusWindow(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := issueUpstreamPeople(t, real)
			seedPanelStates(t, p)
			first := workspaceRead(t, p, apicontract.IssueListArgs{MilestoneState: "open", MilestoneLimit: 1})
			if first.Total != 5 || first.Workspace.Total != 2 || len(first.Workspace.Milestones) != 1 || first.Workspace.Before == 0 {
				t.Fatal(first)
			}
			next := workspaceRead(t, p, apicontract.IssueListArgs{MilestoneState: "open", MilestoneLimit: 1, MilestoneBefore: first.Workspace.Before})
			if next.Workspace.Offset != 1 || next.Workspace.After == 0 || next.Workspace.Before != 0 {
				t.Fatal(next)
			}
			archived := readUpstreamIssuePage(t, p, milestoneHTTPCaller(false), "&workspace=true&milestone_state=closed&milestone_limit=1")
			if *archived.MilestonesTotal != 3 || (*archived.Milestones)[0].State != "closed" {
				t.Fatal(archived)
			}
			idle := workspaceRead(t, p, apicontract.IssueListArgs{MilestoneState: "open", View: "idle"})
			assertIdleMilestoneWire(t, idle)
		})
	}
}

func seedPanelStates(t *testing.T, p *peopleFixture) {
	t.Helper()
	for i := range 5 {
		m := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: fmt.Sprintf("Example phase %d", i), Kind: "milestone", Upstream: "origin"})
		createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Example member", Upstream: "origin", Milestones: []int64{m.ID}})
		if i < 3 {
			member := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Example finished member", Upstream: "origin", Milestones: []int64{m.ID}})
			call, err := p.f.s.PrepareIssueClose(t.Context(), adminCaller(), apicontract.IssueCloseArgs{ID: member.ID})
			if _, err = execute(t.Context(), call, err); err != nil {
				t.Fatal(err)
			}
			call, err = p.f.s.PrepareIssueClose(t.Context(), adminCaller(), apicontract.IssueCloseArgs{ID: m.ID})
			if _, err = execute(t.Context(), call, err); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func assertMultipleMilestoneWire(t *testing.T, page apicontract.IssuePage, links []int64) {
	t.Helper()
	if page.Total != 1 || !slices.Equal(page.Issues[0].Milestones, links) ||
		page.Counts.Views["open"] != 1 || page.Milestones == nil || len(*page.Milestones) != 2 {
		t.Fatal(page)
	}
}

func assertIdleMilestoneWire(t *testing.T, page apicontract.IssuePage) {
	t.Helper()
	if page.Total != 0 || *page.MilestonesTotal != 2 {
		t.Fatal(page)
	}
}
