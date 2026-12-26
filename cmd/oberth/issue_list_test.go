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

func TestIssueWorkerDisplayInTable(t *testing.T) {
	issue := map[string]any{"view": "in-progress", "agent": "agy", "host": "dev-box"}
	if got := issueHolder(issue); got != "agy@dev-box" {
		t.Fatal("run-only agent", got)
	}
	issue["last_worker"] = map[string]any{"owner": "dev-box-agy"}
	if got := issueHolder(issue); got != "agy@dev-box" {
		t.Fatal("a prior claim hid the active run", got)
	}
	issue["view"] = "idle"
	if got := issueHolder(issue); got != "was agy@dev-box" {
		t.Fatal("last worker", got)
	}
}

func TestIssueListTextShowsMilestoneProgress(t *testing.T) {
	b := fake.Bindings()
	long := strings.Repeat("a long milestone title ", 5) + "end"
	milestones := []apicontract.IssueMilestoneRow{
		{ID: 7, Title: long, Due: "2026-12-20", IssueMilestoneCount: model.IssueMilestoneCount{Done: 5, Total: 7, Count: 2}},
		{ID: 8, Title: "next", IssueMilestoneCount: model.IssueMilestoneCount{Total: 1, Count: 1}},
	}
	page := apicontract.IssuePage{Issues: []model.Issue{}, Milestones: &milestones, UnassignedCount: new(1)}
	b.IssueList.Handler = &fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]{Value: page}
	app, out, diagnostic := fixture(t, b)
	if code := app.run(t.Context(), []string{"issue", "list", "--workspace"}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	want := []string{
		"milestone #7 " + long + " 5/7 done",
		"milestone #8 next 0/1 done",
		"1 unassigned",
	}
	if len(lines) < 4 || strings.Join(lines[1:4], "|") != strings.Join(want, "|") {
		t.Fatalf("workspace progress missing:\n%s", out.String())
	}
}
