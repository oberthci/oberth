package main

import (
	"encoding/json"
	"maps"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunListNextPagePreservesEveryFilter(t *testing.T) {
	row, _, found := findCommand(commands(), []string{"run", "list"})
	if !found {
		t.Fatal("run list missing")
	}
	for _, tc := range []struct{ query, cursor, upstreams string }{
		{"repair needs review", "before", `["origin"]`},
		{"--held=false 'quoted'; $(printf unsafe)", "after", `[]`},
	} {
		words := []string{"--since", "2026-01-02T00:00:00Z", "--repo", "origin/team/widget", "--repo", "origin/team/other", "--view", "held", "--status", "running", "--ref", "refs/heads/repair's work", "--ref-glob", "refs/heads/*", "--query", tc.query, "--held", "--own", "--latest=false", "--limit", "1", "--agent", "worker", "--branch", "repair", "--upstreams", tc.upstreams, "--" + tc.cursor, "older"}
		input, problems := row.toolArgs(t.Context(), words, nil, nil)
		if len(problems) != 0 {
			t.Fatal(problems)
		}
		bindings := fake.Bindings()
		bindings.RunList.Handler = &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{Value: apicontract.RunPage{Runs: []apicontract.RunRecord{{RunSummary: stepmodel.RunSummary{ID: "first", Status: "running", Ref: "refs/heads/topic"}}}, NextCursor: "first"}}
		app, out, diag := fixture(t, bindings)
		if code := app.run(t.Context(), append([]string{"run", "list"}, words...)); code != 0 {
			t.Fatal(code, diag.String())
		}
		command := printedRunNextPage(t, out.String())
		got, err := readPrinted(t, command)
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(input, &raw); err != nil {
			t.Fatal(err)
		}
		want := rawFields(raw)
		delete(want, "after")
		want["before"] = "first"
		if err != nil || !maps.Equal(got, want) {
			t.Fatalf("%s read as %v (%v), want %v", command, got, err, want)
		}
	}
}

func TestRunListNextPageReturnsSameFilteredList(t *testing.T) {
	f := newHeldStatusFixture(t)
	since := f.run.CreatedAt.Format(time.RFC3339Nano)
	words := []string{"run", "list", "--repo", f.run.Repo, "--since", since, "--view", "all", "--limit", "1"}
	first, diag, code := runAgreementCLI(t, f, words)
	if code != 0 {
		t.Fatal(code, diag)
	}
	next := printedRunNextPage(t, first)
	copied, ok := shellWords(next)
	if !ok {
		t.Fatal(next)
	}
	second, diag, code := runAgreementCLI(t, f, append(copied[1:], "--json"))
	if code != 0 {
		t.Fatal(code, diag)
	}
	expected, diag, code := runAgreementCLI(t, f, append(words, "--json"))
	if code != 0 {
		t.Fatal(code, diag)
	}
	var page apicontract.RunPage
	if err := json.Unmarshal([]byte(expected), &page); err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || page.NextCursor == "" {
		t.Fatalf("first page lost its cursor: %+v", page)
	}
	expected, diag, code = runAgreementCLI(t, f, append(words, "--before", page.NextCursor, "--json"))
	if code != 0 {
		t.Fatal(code, diag)
	}
	assertRunNextPageJSON(t, []byte(expected), []byte(second))
}

func assertRunNextPageJSON(t *testing.T, expected, actual []byte) {
	t.Helper()
	var want, got apicontract.RunPage
	if err := json.Unmarshal(expected, &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(actual, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) || got.Offset != 1 {
		t.Fatalf("copied hint changed list: got %+v, want %+v", got, want)
	}
}

func printedRunNextPage(t *testing.T, output string) string {
	t.Helper()
	lines := strings.Split(output, "\n")
	for _, line := range lines {
		if strings.HasPrefix(line, "oberth run list --before ") {
			return line
		}
		if command, ok := strings.CutPrefix(line, "Next page: "); ok {
			return command
		}
	}
	t.Fatalf("next page hint missing: %s", output)
	return ""
}
