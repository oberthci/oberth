package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestRunListHelpNamesViewsAndLiveHolds(t *testing.T) {
	app, out, _ := fixture(t, fake.Bindings())
	if app.run(t.Context(), []string{"run", "list", "--help"}) != 0 {
		t.Fatal("run list help failed", out.String())
	}
	text := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{
		"all, running, held, failed-today or passed-today", "running excludes open cycles.",
		"--held (boolean): Runs with live assistance holds.",
		"--repo (string, repeatable):",
		"--after (string): Page newer runs by cursor.",
		"--since (string): Created since this RFC3339 instant. For failed-today and passed-today, finished since this instant.",
		"--query (string): All words in repo, branch, message, run ID or commit.",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("run list help omits %q: %s", want, text)
		}
	}
}

func TestRunListRepoFlagAcceptsRepeatedRepositories(t *testing.T) {
	b := fake.Bindings()
	handler := &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{}
	b.RunList.Handler = handler
	app, _, diag := fixture(t, b)
	args := []string{"run", "list", "--repo", "origin/team/first", "--repo=origin/team/second"}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal(code, diag.String())
	}
	calls, _, _ := handler.Observed()
	if len(calls) != 1 || !slices.Equal(calls[0].Repo, []string{"origin/team/first", "origin/team/second"}) {
		t.Fatal(calls)
	}
}
