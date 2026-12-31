package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestIssueWorkspaceCreateFlags(t *testing.T) {
	b := fake.Bindings()
	h := &fake.Handler[apicontract.IssueCreateArgs, apicontract.IssueResult]{}
	b.IssueCreate.Handler = h
	app, _, diagnostic := fixture(t, b)
	args := []string{"issue", "create", "release", "description", "--kind", "milestone", "--owner", "lane", "--upstream", "global", "--milestones", "[7]", "--due", "2026-12-31", "--labels", `["ready"]`}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	inputs, _, _ := h.Observed()
	q := inputs[0]
	if q.Owner != "lane" || q.Kind != "milestone" || q.Upstream != "global" || len(q.Milestones) == 0 || q.Milestones[0] != 7 || q.Due == nil || *q.Due != "2026-12-31" {
		t.Fatal(q)
	}
	if !slices.Equal(q.Labels, []string{"ready"}) {
		t.Fatal(q)
	}
}

func TestIssueWorkspaceUpdateFlags(t *testing.T) {
	b := fake.Bindings()
	update := &fake.Handler[apicontract.IssueUpdateArgs, apicontract.IssueResult]{}
	b.IssueUpdate.Handler = update
	app, _, diagnostic := fixture(t, b)
	args := []string{"issue", "update", "8", "--expected-revision", "2", "--expected-body-sha256", strings.Repeat("a", 64), "--labels", "[]", "--milestones", "[]", "--due=", "--owner="}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	updates, _, _ := update.Observed()
	q := updates[0]
	if q.ExpectedBodySHA256 == nil || *q.ExpectedBodySHA256 != strings.Repeat("a", 64) {
		t.Fatal("body precondition lost", q)
	}
	checkClearedOwner(t, q.Owner)
	if q.ID != 8 || q.ExpectedRevision == nil || *q.ExpectedRevision != 2 || q.Labels == nil || q.Milestones == nil || len(q.Milestones) != 0 || q.Due == nil || *q.Due != "" {
		t.Fatal(q)
	}
}
func checkClearedOwner(t *testing.T, owner *string) {
	t.Helper()
	if owner == nil || *owner != "" {
		t.Fatal("owner was not cleared")
	}
}

func TestIssueWorkspaceListFlags(t *testing.T) {
	b := fake.Bindings()
	list := &fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]{}
	b.IssueList.Handler = list
	app, _, diagnostic := fixture(t, b)
	if code := app.run(t.Context(), []string{"issue", "list", "--owner", "lane", "--milestone", "7", "--label", `["verified in walk","ready"]`, "--kind", "manual", "--workspace", "--workspace-milestone", "7", "--unassigned", "--upstreams", `["origin"]`}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	lists, _, _ := list.Observed()
	if lists[0].Owner != "lane" || lists[0].Milestone != 7 || !slices.Equal(lists[0].Labels, []string{"verified in walk", "ready"}) || !lists[0].Workspace || !lists[0].Unassigned || lists[0].WorkspaceMilestone != 7 || !slices.Equal(lists[0].Upstreams, []string{"origin"}) {
		t.Fatal(lists)
	}
}

func TestIssueLabelsRejectIncrementalFlags(t *testing.T) {
	for _, operation := range []string{"create", "update"} {
		for _, flag := range []string{"--add-labels", "--remove-labels"} {
			app, _, diagnostic := fixture(t, fake.Bindings())
			args := []string{"issue", operation, "1"}
			if operation == "create" {
				args = append(args, "body")
			}
			if code := app.run(t.Context(), append(args, flag, `["ready"]`)); code == 0 {
				t.Fatal("incremental label flag accepted", args, diagnostic.String())
			}
		}
	}
}

func TestIssueMembershipEditAndPanelFlags(t *testing.T) {
	b := fake.Bindings()
	update := &fake.Handler[apicontract.IssueUpdateArgs, apicontract.IssueResult]{}
	list := &fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]{}
	b.IssueUpdate.Handler, b.IssueList.Handler = update, list
	app, _, diagnostic := fixture(t, b)
	if code := app.run(t.Context(), []string{"issue", "update", "8", "--add-milestones", "[2,3]", "--remove-milestones", "[1]"}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	edits, _, _ := update.Observed()
	if len(edits) != 1 || !slices.Equal(edits[0].AddMilestones, []int64{2, 3}) || !slices.Equal(edits[0].RemoveMilestones, []int64{1}) {
		t.Fatal(edits)
	}
	if code := app.run(t.Context(), []string{"issue", "list", "--workspace", "--milestone-query", "Phase", "--milestone-limit", "7", "--milestone-before", "3"}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	pages, _, _ := list.Observed()
	if len(pages) != 1 || pages[0].MilestoneQuery != "Phase" || pages[0].MilestoneLimit != 7 || pages[0].MilestoneBefore != 3 || !pages[0].Workspace {
		t.Fatal(pages)
	}
}

func TestIssueMutationsRejectSingleMilestoneFlag(t *testing.T) {
	for _, operation := range []string{"create", "update"} {
		app, _, diagnostic := fixture(t, fake.Bindings())
		args := []string{"issue", operation, "1"}
		if operation == "create" {
			args = append(args, "Description")
		}
		args = append(args, "--milestone", "7")
		if code := app.run(t.Context(), args); code == 0 {
			t.Fatal("removed membership flag accepted", args, diagnostic.String())
		}
	}
}
