package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestIssueDeliveryActivityAndPresenceInCLI(t *testing.T) {
	b := fake.Bindings()
	issue := model.Issue{ID: 1, Title: "Branch work", Repo: "origin/team/repo", Branch: "topic", Delivery: "released", View: "merged"}
	issue.Activity = []model.IssueActivity{{Time: time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC), Kind: "mcp", Summary: "last call 1s ago", Status: "online", Actor: "worker", Calls: 8}}
	get := &fake.Handler[apicontract.IssueGetArgs, model.Issue]{Value: issue}
	b.IssueGet.Handler = get
	b.IssueList.Handler = &fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]{Value: apicontract.IssuePage{Issues: []model.Issue{issue}, Total: 1, Finished: &apicontract.IssueFinished{Count: 1}, Agents: &model.AgentsOnline{Count: 1, ByVendor: map[string]int{"other": 1}}}}
	app, out, diagnostic := fixture(t, b)
	if code := app.run(t.Context(), []string{"issue", "get", "1", "--activity", "24h"}); code != 0 {
		t.Fatal(diagnostic.String())
	}
	inputs, _, _ := get.Observed()
	if len(inputs) != 1 || inputs[0].Activity != "24h" || !strings.Contains(out.String(), "delivery: released") || !strings.Contains(out.String(), "last call 1s ago") {
		t.Fatal(inputs, out.String())
	}
	out.Reset()
	if code := app.run(t.Context(), []string{"issue", "list"}); code != 0 {
		t.Fatal(diagnostic.String())
	}
	if strings.Contains(out.String(), "agents / by actor") {
		t.Fatal("presence disclosed actor identities", out.String())
	}
	for _, want := range []string{"merged", "agents / count: 1", "agents / by vendor / other: 1", "finished / count: 1"} {
		if !strings.Contains(out.String(), want) {
			t.Fatal(want, out.String())
		}
	}
}

func TestIssueListAgentFactsStayCompact(t *testing.T) {
	for _, rows := range []any{nil, []any{}, []any{map[string]any{"agent": "lane-1", "host": "node", "issues": []any{json.Number("2323")}, "last_seen": "2026-12-11T12:00:00Z"}}} {
		page := map[string]any{"agents": map[string]any{"count": json.Number("1"), "by_vendor": map[string]any{"other": json.Number("1")}, "rows": rows}}
		for _, detail := range []bool{false, true} {
			var out bytes.Buffer
			if err := renderIssues(&out, page, detail); err != nil {
				t.Fatal(err)
			}
			text := out.String()
			if strings.Contains(text, "agents / rows") || strings.Contains(text, "agents.rows") || strings.Contains(text, "lane-1") {
				t.Fatal("agent roster leaked into issue list text", text)
			}
			if !strings.Contains(text, "agents / count: 1") || !strings.Contains(text, "agents / by vendor / other: 1") {
				t.Fatal("agent summary missing", text)
			}
		}
	}
}
