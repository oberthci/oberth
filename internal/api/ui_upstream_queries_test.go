package api_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestUIHTTPUpstreamQueriesStayHTTPOnly(t *testing.T) {
	issues := &fake.Handler[apicontract.IssueListViewArgs, apicontract.IssuePage]{}
	counts := &fake.Handler[apicontract.UpstreamViewArgs, apicontract.RunCounts]{}
	f := setup(t, func(c *api.Config, _ *apicontract.Bindings) {
		c.Views.Issues.Handler = issues
		c.Views.Counts.Handler = counts
	})
	for _, query := range []string{"", "?upstreams=*", "?upstreams=", "?upstreams=origin,mirror"} {
		assertSuccess(t, request(f, "GET", "/api/issues"+query, nil))
		assertSuccess(t, request(f, "GET", "/api/runs/counts"+query, nil))
	}
	inputs, _, calls := issues.Observed()
	totals, _, countCalls := counts.Observed()
	if len(inputs) != 4 || calls != 4 || len(totals) != 4 || countCalls != 4 {
		t.Fatal("existing read was not called once per request")
	}
	assertUpstreamQueries(t, []*string{inputs[0].Upstreams, inputs[1].Upstreams, inputs[2].Upstreams, inputs[3].Upstreams})
	assertUpstreamQueries(t, []*string{totals[0].Upstreams, totals[1].Upstreams, totals[2].Upstreams, totals[3].Upstreams})
	for _, path := range []string{"/api/issues?upstreams=origin&upstreams=mirror", "/api/runs/counts?upstreams=origin&upstreams=mirror"} {
		if got := request(f, "GET", path, nil); got.Code != 400 {
			t.Fatal("duplicate selector accepted", got.Code)
		}
	}
	if got := rpc(f, "issue_list", map[string]any{"upstreams": "origin"}); !strings.Contains(got.Body.String(), `"isError":true`) || !strings.Contains(got.Body.String(), "A JSON field is unknown.") {
		t.Fatal("HTTP selector expanded tool arguments", got.Code, got.Body.String())
	}
}

func assertUpstreamQueries(t *testing.T, queries []*string) {
	t.Helper()
	for i, want := range []*string{nil, new("*"), new(""), new("origin,mirror")} {
		got := queries[i]
		if (got == nil) != (want == nil) || got != nil && *got != *want {
			t.Fatal("query lost omitted/All/None/selection", i, got)
		}
	}
}

func TestIssueWorkspaceHTTPSelectorsStayReadOnly(t *testing.T) {
	issues := &fake.Handler[apicontract.IssueListViewArgs, apicontract.IssuePage]{}
	f := setup(t, func(c *api.Config, _ *apicontract.Bindings) { c.Views.Issues.Handler = issues })
	assertSuccess(t, request(f, "GET", "/api/issues?workspace=true&unassigned=true&upstreams=origin", nil))
	inputs, _, calls := issues.Observed()
	if calls != 1 || len(inputs) != 1 || !inputs[0].Workspace || !inputs[0].Unassigned || inputs[0].Upstreams == nil || *inputs[0].Upstreams != "origin" {
		t.Fatal("workspace view lost its scoped selectors", inputs)
	}
	for _, field := range []string{"workspace", "unassigned"} {
		got := rpc(f, "issue_list", map[string]any{field: true})
		if !strings.Contains(got.Body.String(), `"isError":true`) || !strings.Contains(got.Body.String(), "A JSON field is unknown.") {
			t.Fatal("web-only selector reached the tool", field, got.Body.String())
		}
	}
}
