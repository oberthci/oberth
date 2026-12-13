package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestIssueShortTitleCLIReaders(t *testing.T) {
	b := fake.Bindings()
	v := model.Issue{ID: 1, Title: "Full invented task", ShortTitle: "Compact invented name"}
	b.IssueList.Handler = &fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]{Value: apicontract.IssuePage{Issues: []model.Issue{v}, Total: 1}}
	b.IssueGet.Handler = &fake.Handler[apicontract.IssueGetArgs, model.Issue]{Value: v}
	app, out, diag := fixture(t, b)
	if code := app.run(t.Context(), []string{"issue", "list"}); code != 0 {
		t.Fatal(diag.String())
	}
	if !strings.Contains(out.String(), v.ShortTitle) || strings.Contains(out.String(), v.Title) {
		t.Fatal("list did not prefer short title", out.String())
	}
	out.Reset()
	if code := app.run(t.Context(), []string{"issue", "get", "1"}); code != 0 {
		t.Fatal(diag.String())
	}
	if !strings.Contains(out.String(), v.Title) {
		t.Fatal("detail lost full title", out.String())
	}
}

func TestIssueShortTitleCLIWriters(t *testing.T) {
	b := fake.Bindings()
	create := &fake.Handler[apicontract.IssueCreateArgs, apicontract.IssueResult]{}
	update := &fake.Handler[apicontract.IssueUpdateArgs, apicontract.IssueResult]{}
	b.IssueCreate.Handler = create
	b.IssueUpdate.Handler = update
	app, _, diag := fixture(t, b)
	if code := app.run(t.Context(), []string{"issue", "create", "Invented task", "Description", "--short-title", "Brief name"}); code != 0 {
		t.Fatal(diag.String())
	}
	inputs, _, _ := create.Observed()
	if len(inputs) != 1 || inputs[0].ShortTitle != "Brief name" {
		t.Fatal("create flag lost", inputs)
	}
	for _, value := range []string{"New name", ""} {
		if code := app.run(t.Context(), []string{"issue", "update", "1", "--short-title", value}); code != 0 {
			t.Fatal(diag.String())
		}
	}
	edits, _, _ := update.Observed()
	if len(edits) != 2 || edits[0].ShortTitle == nil || *edits[0].ShortTitle != "New name" || edits[1].ShortTitle == nil || *edits[1].ShortTitle != "" {
		t.Fatal("update/clear flag lost", edits)
	}
}

func TestIssueShortTitleCLIMilestoneRow(t *testing.T) {
	b := fake.Bindings()
	m := model.Issue{ID: 7, Title: "Full invented plan", ShortTitle: "Brief plan"}
	b.IssueList.Handler = &fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]{Value: apicontract.IssuePage{Issues: []model.Issue{}, Workspace: &apicontract.IssueWorkspace{
		Milestones: []apicontract.IssueMilestone{{Issue: m, Counts: &model.IssueCounts{Open: 1}}},
	}}}
	app, out, diag := fixture(t, b)
	if code := app.run(t.Context(), []string{"issue", "list", "--workspace"}); code != 0 {
		t.Fatal(diag.String())
	}
	if !strings.Contains(out.String(), "milestone #7 Brief plan: 1 open") || strings.Contains(out.String(), m.Title) {
		t.Fatal("milestone row did not prefer the short title", out.String())
	}
}
