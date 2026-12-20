package service_test

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestIssueDetailMilestoneSummary(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) { checkIssueDetailMilestone(t, issueUpstreamPeople(t, real)) })
	}
}

func readIssueDetail(t *testing.T, p *peopleFixture, id int64) (model.Issue, map[string]json.RawMessage) {
	t.Helper()
	call, err := p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: id, Activity: "all"})
	got, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]json.RawMessage
	if err = json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	return got, wire
}

func checkIssueDetailMilestone(t *testing.T, p *peopleFixture) {
	t.Helper()
	root := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Release plan", Kind: "milestone", Upstream: "origin"})
	child := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Component", Kind: "milestone", Upstream: "origin", Milestones: []int64{root.ID}})
	issue := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Task", Upstream: "origin", Milestones: []int64{child.ID}})
	done := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Done", Upstream: "origin", Milestones: []int64{child.ID}})
	closeCall, err := p.f.s.PrepareIssueClose(t.Context(), workerCaller(), apicontract.IssueCloseArgs{ID: done.ID})
	if _, err = execute(t.Context(), closeCall, err); err != nil {
		t.Fatal(err)
	}
	got, wire := readIssueDetail(t, p, issue.ID)
	summary := requireIssueMilestoneSummary(t, wire, child.ID)
	if got.Revision != issue.Revision || !got.UpdatedAt.Equal(issue.UpdatedAt) || got.Body != issue.Body {
		t.Fatal("observation changed authored issue", got)
	}
	checkDetailWorkspaceCounts(t, p, child.ID, summary)
	checkIssueDetailMilestoneScope(t, p, root)
}

func requireIssueMilestoneSummary(t *testing.T, wire map[string]json.RawMessage, id int64) *model.IssueCounts {
	t.Helper()
	var summary struct {
		ID     int64
		Title  string
		Counts *model.IssueCounts
	}
	if len(wire["milestone_summary"]) == 0 {
		t.Fatal("detail missing milestone summary")
	}
	if err := json.Unmarshal(wire["milestone_summary"], &summary); err != nil {
		t.Fatal(err)
	}
	if summary.ID != id || summary.Title != "Component" || summary.Counts == nil || summary.Counts.Views["open"] != 1 || summary.Counts.Views["closed"] != 1 || summary.Counts.Views["todo"] != 1 {
		t.Fatalf("wrong milestone summary: %+v", summary)
	}
	return summary.Counts
}

func checkDetailWorkspaceCounts(t *testing.T, p *peopleFixture, id int64, summary *model.IssueCounts) {
	t.Helper()
	page := workspaceRead(t, p, apicontract.IssueListArgs{WorkspaceMilestone: id, Milestone: id, Limit: 1})
	for _, m := range page.Workspace.Milestones {
		if m.ID == id && (m.Counts.Views["open"] != summary.Views["open"] || m.Counts.Views["closed"] != summary.Views["closed"]) {
			t.Fatal("summary disagrees with workspace", m)
		}
	}
}

func checkIssueDetailMilestoneScope(t *testing.T, p *peopleFixture, root model.Issue) {
	t.Helper()
	unlinked := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Unlinked", Upstream: "origin"})
	_, wire := readIssueDetail(t, p, unlinked.ID)
	if _, ok := wire["milestone_summary"]; ok {
		t.Fatal("unlinked issue invented milestone")
	}
	move, err := p.f.s.PrepareIssueUpdate(t.Context(), adminCaller(), apicontract.IssueUpdateArgs{ID: root.ID, Upstream: new("global")})
	if _, err = execute(t.Context(), move, err); err != nil {
		t.Fatal(err)
	}
	linked := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Global parent", Upstream: "origin", Milestones: []int64{root.ID}})
	_, wire = readIssueDetail(t, p, linked.ID)
	if _, ok := wire["milestone_summary"]; ok {
		t.Fatal("hidden milestone leaked", string(wire["milestone_summary"]))
	}
}
