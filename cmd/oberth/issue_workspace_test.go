package main

import (
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestIssueWorkspaceCreateFlags(t *testing.T) {
	b := fake.Bindings()
	h := &fake.Handler[apicontract.IssueCreateArgs, apicontract.IssueResult]{}
	b.IssueCreate.Handler = h
	app, _, diagnostic := fixture(t, b)
	args := []string{"issue", "create", "release", "description", "--kind", "milestone", "--upstream", "global", "--milestone", "7", "--due", "2026-12-31", "--labels", `["ready"]`}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	inputs, _, _ := h.Observed()
	q := inputs[0]
	if q.Kind != "milestone" || q.Upstream != "global" || q.Milestone == nil || *q.Milestone != 7 || q.Due == nil || *q.Due != "2026-12-31" {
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
	args := []string{"issue", "update", "8", "--expected-revision", "2", "--labels", "[]", "--milestone", "0", "--due="}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	updates, _, _ := update.Observed()
	q := updates[0]
	if q.ID != 8 || q.ExpectedRevision == nil || *q.ExpectedRevision != 2 || q.Labels == nil || q.Milestone == nil || *q.Milestone != 0 || q.Due == nil || *q.Due != "" {
		t.Fatal(q)
	}
}
func TestIssueWorkspaceListFlags(t *testing.T) {
	b := fake.Bindings()
	list := &fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]{}
	b.IssueList.Handler = list
	app, _, diagnostic := fixture(t, b)
	if code := app.run(t.Context(), []string{"issue", "list", "--milestone", "7", "--label", "verified in walk", "--kind", "manual", "--workspace", "--workspace-milestone", "7", "--unassigned", "--upstreams", `["origin"]`}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	lists, _, _ := list.Observed()
	if lists[0].Milestone != 7 || lists[0].Label != "verified in walk" || !lists[0].Workspace || !lists[0].Unassigned || lists[0].WorkspaceMilestone != 7 || !slices.Equal(lists[0].Upstreams, []string{"origin"}) {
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

func TestIssueBlockedReasonFlags(t *testing.T) {
	b := fake.Bindings()
	update := &fake.Handler[apicontract.IssueUpdateArgs, apicontract.IssueResult]{}
	b.IssueUpdate.Handler = update
	app, _, diagnostic := fixture(t, b)
	if code := app.run(t.Context(), []string{"issue", "update", "8", "--work-status", "waiting", "--waiting-reason", "Needs owner input", "--waiting-detail", "Longer detail"}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	inputs, _, _ := update.Observed()
	if len(inputs) != 1 || inputs[0].WaitingReason == nil || *inputs[0].WaitingReason != "Needs owner input" || inputs[0].WaitingDetail == nil || *inputs[0].WaitingDetail != "Longer detail" {
		t.Fatal(inputs)
	}
}
