package main

import (
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"strconv"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
)

func TestCLIIssueRetiredFlagsRefused(t *testing.T) {
	for _, flag := range []string{"--stale", "--exclude-stale", "--stale-after=1h", "--active-stale-after=1h"} {
		app, _, diagnostic := fixture(t, fake.Bindings())
		if code := app.run(t.Context(), []string{"issue", "list", flag}); code == 0 {
			t.Fatal("accepted removed flag", flag, diagnostic.String())
		}
	}
}

func TestCLIIssueViewWords(t *testing.T) {
	page := apicontract.IssuePage{Issues: []model.Issue{}, Total: 7}
	for i, view := range []string{"working", "review", "blocked", "idle", "merged", "backlog", "closed"} {
		issue := model.Issue{ID: int64(i + 1), Title: "word parity", View: view, State: model.IssueOpen}
		if view == "closed" {
			issue.State = model.IssueClosed
		}
		page.Issues = append(page.Issues, issue)
		page.Counts.CountIssue(view, "", 1)
	}
	b := fake.Bindings()
	b.IssueList.Handler = &fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]{Value: page}
	app, out, diagnostic := fixture(t, b)
	if code := app.run(t.Context(), []string{"issue", "list"}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	for _, view := range []string{"working", "review", "blocked", "idle", "merged", "backlog", "closed"} {
		if !strings.Contains(out.String(), view) {
			t.Fatal("missing web view word", view, out.String())
		}
	}
	for _, line := range strings.Split(out.String(), "\n") {
		if !strings.Contains(line, "word parity") {
			continue
		}
		fields := strings.Fields(line)
		id, err := strconv.Atoi(fields[0])
		if err != nil {
			t.Fatal(err)
		}
		want := page.Issues[id-1].View
		if fields[1] != want {
			t.Fatal("row view differs from web", line, want)
		}
	}
	for _, retired := range []string{"todo", "active", "waiting", "landed", "stale"} {
		if strings.Contains(out.String(), retired) {
			t.Fatal("CLI printed retired word", retired, out.String())
		}
	}
}
