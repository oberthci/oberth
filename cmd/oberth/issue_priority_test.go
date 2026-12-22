package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestIssuePriorityCLIFlags(t *testing.T) {
	b := fake.Bindings()
	create := b.IssueCreate.Handler.(*fake.Handler[apicontract.IssueCreateArgs, apicontract.IssueResult])
	update := b.IssueUpdate.Handler.(*fake.Handler[apicontract.IssueUpdateArgs, apicontract.IssueResult])
	list := b.IssueList.Handler.(*fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage])
	app, _, diagnostic := fixture(t, b)
	for _, priority := range []string{"high", "medium", "low"} {
		for _, args := range [][]string{{"issue", "create", "Sample", "Body", "--priority", priority}, {"issue", "update", "1", "--priority", priority}, {"issue", "list", "--priority", priority}} {
			if code := app.run(t.Context(), args); code != 0 {
				t.Fatal(args, code, diagnostic.String())
			}
		}
	}
	creates, _, _ := create.Observed()
	updates, _, _ := update.Observed()
	lists, _, _ := list.Observed()
	for i, priority := range []string{"high", "medium", "low"} {
		if creates[i].Priority == nil || *creates[i].Priority != priority || updates[i].Priority == nil || *updates[i].Priority != priority || lists[i].Priority != priority {
			t.Fatal("priority flag lost", creates, updates, lists)
		}
	}
}

func TestIssuePriorityCLICounts(t *testing.T) {
	raw, _ := json.Marshal(apicontract.IssuePage{Issues: []model.Issue{}, Counts: model.IssueCounts{Views: map[string]int{"open": 6}, Priorities: map[string]int{"high": 1, "medium": 2, "low": 3}}})
	var value any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(&value); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := renderIssues(&out, value.(map[string]any), false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"6 open", "1 high", "2 medium", "3 low"} {
		if !strings.Contains(out.String(), want) {
			t.Fatal(want, out.String())
		}
	}
}

func TestIssueListPriorityHelpIncludesBacklog(t *testing.T) {
	app, out, diagnostic := fixture(t, fake.Bindings())
	if code := app.run(t.Context(), []string{"issue", "list", "--help"}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	if !strings.Contains(out.String(), "High, medium, low, backlog") {
		t.Fatal("priority help omits backlog", out.String())
	}
}
