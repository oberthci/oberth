package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestIssueListLeadsWithCountsAndContinuesBothWays(t *testing.T) {
	b := fake.Bindings()
	page := apicontract.IssuePage{Issues: []model.Issue{{Priority: model.IssueMedium, ID: 51, Title: "queued work", View: "backlog", State: model.IssueOpen}},
		Counts: model.IssueCounts{Priorities: map[string]int{"medium": 1236}, Views: map[string]int{"open": 1236, "closed": 480, "backlog": 900, "in-progress": 12, "idle": 320, "todo": 904}}, Total: 1236, Offset: 50, NextBefore: 51, NextAfter: 51}
	list := &fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]{Value: page}
	b.IssueList.Handler = list
	app, out, diagnostic := fixture(t, b)
	if code := app.run(t.Context(), []string{"issue", "list", "--after", "101", "--view", "idle"}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if lines[0] != "1236 open (12 in-progress, 320 idle, 904 not started), 900 backlog, 480 closed, 0 high, 1236 medium, 0 low" || lines[1] != "Showing 51-51 of 1236." {
		t.Fatalf("count summary is not first:\n%s", out.String())
	}
	// Commands stand on lines of their own, whole and copyable.
	if strings.Join(lines[len(lines)-4:], "|") != "Older page:|oberth issue list --before 51|Newer page:|oberth issue list --after 51" || !strings.Contains(out.String(), "queued work") || strings.Contains(out.String(), "issues[0]") {
		t.Fatalf("page or continuations missing:\n%s", out.String())
	}
	inputs, _, _ := list.Observed()
	if len(inputs) != 1 || inputs[0].After != 101 || inputs[0].View != "idle" {
		t.Fatalf("flags did not reach issue_list: %+v", inputs)
	}
}

func TestIssueListTextShowsWorkspaceAndUnknownDelivery(t *testing.T) {
	b := fake.Bindings()
	long := strings.Repeat("a long milestone title ", 5) + "end"
	page := apicontract.IssuePage{DeliveryIncomplete: true, Counts: model.IssueCounts{Open: 3, DeliveryIncomplete: true}, Issues: []model.Issue{}, Workspace: &apicontract.IssueWorkspace{
		Milestones: []apicontract.IssueMilestone{
			{Issue: model.Issue{ID: 7, Title: long, Due: "2026-12-20"}, Counts: &model.IssueCounts{Open: 2, Closed: 5, Merged: 4}},
			{Issue: model.Issue{ID: 8, Title: "next"}, Counts: &model.IssueCounts{Open: 1, DeliveryIncomplete: true}},
		},
		Unassigned: model.IssueCounts{Open: 1, DeliveryIncomplete: true},
	}}
	b.IssueList.Handler = &fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]{Value: page}
	app, out, diagnostic := fixture(t, b)
	if code := app.run(t.Context(), []string{"issue", "list", "--workspace"}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	want := []string{
		"delivery unknown: evidence was not read in time; read again",
		"milestone #7 " + long + " (due 2026-12-20): 2 open, 5 closed, 4 merged, 0 released",
		"milestone #8 next: 1 open, 0 closed, delivery unknown",
		"unassigned: 1 open, 0 closed, delivery unknown",
	}
	if len(lines) < 5 || strings.Join(lines[1:5], "|") != strings.Join(want, "|") {
		t.Fatalf("workspace rows or delivery notice missing:\n%s", out.String())
	}
}
