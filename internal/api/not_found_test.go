package api_test

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestNotFoundScopeAndCanonicalServer(t *testing.T) {
	for _, code := range []publicerr.Code{publicerr.NotFound, publicerr.Conflict} {
		t.Run(string(code), func(t *testing.T) {
			problem := publicerr.New(code, "Object unavailable.", "Select a visible object.", nil)
			problem.Detail = "Existing public detail."
			problem.Context = []string{"Required context."}
			problem.ID = "fixture"
			f := setup(t, func(c *api.Config, b *apicontract.Bindings) {
				c.BrowserOrigins = []string{"https://canonical.example:8443/some/path"}
				b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Error: problem}
				b.RepoList.Handler = &fake.Handler[apicontract.RepoListArgs, apicontract.RepoPage]{Error: problem}
			})
			who := admin()
			who.Actor.Identity = "asked-user"
			f.auth.Set(who, nil)
			checkLookupTransports(t, f, problem)
			if problem.Detail != "Existing public detail." {
				t.Fatal("shared refusal mutated")
			}
			// Authentication failures and unknown routes carry no lookup identity.
			r := httptest.NewRequest("GET", "/api/runs/12345678", nil)
			w := httptest.NewRecorder()
			f.server.Handler().ServeHTTP(w, r)
			if w.Code != 401 || strings.Contains(w.Body.String(), "Identity:") {
				t.Fatal(w.Body.String())
			}
			w = request(f, "GET", "/unknown", nil)
			if w.Code != 404 || strings.Contains(w.Body.String(), "Identity:") {
				t.Fatal(w.Body.String())
			}
		})
	}
}

func TestNotFoundAdditionalRunTransports(t *testing.T) {
	problem := publicerr.New(publicerr.NotFound, "Run not found.", "Select a visible run.", nil)
	f := setup(t, func(c *api.Config, b *apicontract.Bindings) {
		b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Error: problem}
		b.RunPurge.Handler = &fake.Handler[apicontract.RunPurgeArgs, apicontract.Receipt]{Error: problem}
		b.RunWait.Handler = &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{PrepareError: problem}
	})
	resource, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "resources/read", "params": map[string]any{"uri": "run://12345678"}})
	replies := map[string]*httptest.ResponseRecorder{
		"resource":       request(f, "POST", "/mcp", resource),
		"administration": request(f, "POST", "/api/admin/run-purge", []byte(`{"id":"12345678","what":"logs","reason":"cleanup"}`)),
		"observation":    taskRequest(f, "tools/call", map[string]any{"name": "run_wait", "arguments": map[string]any{"id": "12345678"}}, true),
	}
	for name, response := range replies {
		var envelope struct {
			Detail string
			Error  struct{ Data struct{ Detail string } }
			Result struct{ Content []struct{ Text string } }
		}
		if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		detail := envelope.Detail
		if name == "resource" {
			detail = envelope.Error.Data.Detail
		}
		if name == "observation" {
			if len(envelope.Result.Content) != 1 {
				t.Fatal(response.Body.String())
			}
			var problem struct{ Detail string }
			if err := json.Unmarshal([]byte(envelope.Result.Content[0].Text), &problem); err != nil {
				t.Fatal(err)
			}
			detail = problem.Detail
		}
		if detail != "Server: \"http://example.com\"\nIdentity: \"operator\"" {
			t.Errorf("%s: %s", name, response.Body.String())
		}
	}
}

func assertLookupRefusal(t *testing.T, body []byte, problem *publicerr.Error, detail string) {
	t.Helper()
	body, _ = apicontract.RemedyMessages(body)
	var got struct {
		ID, Reason, Remedy, Detail string
		Context                    []string
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.Detail != detail || got.ID != problem.ID || got.Reason != problem.Reason() || got.Remedy != problem.Remedy() || len(got.Context) != 1 || got.Context[0] != problem.Context[0] {
		t.Fatalf("public refusal changed: %s", body)
	}
}

func checkLookupTransports(t *testing.T, f *fixture, problem *publicerr.Error) {
	t.Helper()
	for _, query := range []struct {
		tool, path string
		args       any
		scoped     bool
	}{
		{"run_get", "/api/runs/12345678", map[string]any{"id": "12345678"}, true},
		{"repo_list", "/api/repos", nil, false},
	} {
		for _, transport := range []string{"MCP", "HTTP"} {
			var body []byte
			if transport == "HTTP" {
				body = request(f, "GET", query.path, nil).Body.Bytes()
			} else {
				var wire struct {
					Result struct{ Content []struct{ Text string } }
				}
				if err := json.Unmarshal(rpc(f, query.tool, query.args).Body.Bytes(), &wire); err != nil {
					t.Fatal(err)
				}
				body = []byte(wire.Result.Content[0].Text)
			}
			want := problem.Detail
			if query.scoped && problem.Code() == publicerr.NotFound {
				want += "\nServer: \"https://canonical.example:8443\"\nIdentity: \"asked-user\""
			}
			assertLookupRefusal(t, body, problem, want)
		}
	}
}

type issueRowWire struct {
	ID    int64
	Error *struct {
		Code                   publicerr.Code
		Reason, Remedy, Detail string
	}
	Issue *model.Issue
}

func TestNotFoundIssueManyRowsPreserveOtherResults(t *testing.T) {
	missing := publicerr.New(publicerr.NotFound, "Issue not found.", "Select a visible issue.", nil)
	missing.Detail = "Existing detail."
	conflict := publicerr.New(publicerr.Conflict, "Issue changed.", "Read it again.", nil)
	conflict.Detail = "Conflict detail."
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		b.IssueGetMany.Handler = &fake.Handler[apicontract.IssueGetManyArgs, apicontract.IssueManyResult]{Value: apicontract.IssueManyResult{Issues: []apicontract.IssueResult{
			{ID: 1, Error: missing}, {ID: 2, Error: conflict}, {ID: 3, Issue: &model.Issue{ID: 3, Title: "Visible issue"}},
		}}}
	})
	for range 2 {
		w := rpc(f, "issue_get_many", map[string]any{"ids": []int64{1, 2, 3}})
		var wire struct {
			Result struct {
				Content           []struct{ Text string }
				StructuredContent json.RawMessage
				IsError           bool
			}
		}
		if err := json.Unmarshal(w.Body.Bytes(), &wire); err != nil {
			t.Fatal(err)
		}
		if w.Code != 200 || wire.Result.IsError || len(wire.Result.Content) != 1 {
			t.Fatal(w.Code, w.Body.String())
		}
		if wire.Result.Content[0].Text != string(wire.Result.StructuredContent) {
			t.Fatal("text and structured batch results differ")
		}
		var batch struct{ Issues []issueRowWire }
		if err := json.Unmarshal(remedyFixture(t, wire.Result.StructuredContent), &batch); err != nil {
			t.Fatal(err)
		}
		assertBatchOtherRows(t, batch.Issues, conflict)
		assertBatchMissingRow(t, batch.Issues[0], missing)
	}
	if missing.Detail != "Existing detail." || conflict.Detail != "Conflict detail." {
		t.Fatal("shared batch errors mutated")
	}
}

func assertBatchMissingRow(t *testing.T, row issueRowWire, missing *publicerr.Error) {
	t.Helper()
	if row.ID != 1 || row.Error == nil {
		t.Fatal("missing refused row", row)
	}
	e := row.Error
	if e.Code != publicerr.NotFound || e.Reason != missing.Reason() || e.Remedy != missing.Remedy() || e.Detail != "Existing detail.\nServer: \"http://example.com\"\nIdentity: \"operator\"" {
		t.Fatalf("missing batch lookup diagnostics: %+v", e)
	}
}

func assertBatchOtherRows(t *testing.T, rows []issueRowWire, conflict *publicerr.Error) {
	t.Helper()
	if len(rows) != 3 {
		t.Fatal("batch row count changed", len(rows))
	}
	second, third := rows[1], rows[2]
	if second.ID != 2 || second.Error == nil {
		t.Fatal("missing conflict row", second)
	}
	if second.Error.Detail != conflict.Detail || second.Error.Code != publicerr.Conflict {
		t.Fatal("conflict row changed", second)
	}
	if third.ID != 3 || third.Error != nil || third.Issue == nil || third.Issue.Title != "Visible issue" {
		t.Fatal("visible row changed", third)
	}
}
