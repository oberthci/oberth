package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssueBacklogPriorityFilterSurfaces(t *testing.T) {
	s, db, _, _ := serverReadFixture(t)
	_, err := db.ExecContext(t.Context(), `DELETE FROM issues`)
	serverReadOK(t, err)
	who := actor.Actor{Identity: "worker", AuthMethod: "key", Fingerprint: "bench", Scope: []string{"origin"}}
	ids := map[string]int64{}
	for _, priority := range []model.IssuePriority{model.IssueHigh, model.IssueMedium, model.IssueLow, model.IssueBacklog} {
		row, err := s.CreateIssue(t.Context(), stateport.Action{Actor: who.Identity}, model.Issue{Kind: model.IssueManual, Title: "Filter sample", Upstream: "origin", Priority: priority})
		serverReadOK(t, err)
		ids[string(priority)] = row.ID
	}
	active, err := s.CreateIssue(t.Context(), stateport.Action{Actor: who.Identity}, model.Issue{Kind: model.IssueManual, Title: "Requested work", Upstream: "origin", Priority: model.IssueBacklog})
	serverReadOK(t, err)
	serverReadOK(t, s.ChangeIssueLock(t.Context(), stateport.Action{Actor: who.Identity}, stateport.IssueLockRequest{ID: active.ID, Owner: who.Identity, Agent: "active-worker"}))
	svc := newServerBenchService(t, s, db)
	caller := apicontract.Caller{Actor: who, CredentialID: "bench"}
	registry, err := api.Builtin(svc.Bindings())
	serverReadOK(t, err)
	server, err := api.New(api.Config{Observations: svc, Auth: apifake.NewAuth(caller), Registry: registry, Views: svc.Views(), Runtime: apifake.NewClock().Runtime(), Classify: publicerr.Classify, FailureLog: slog.New(slog.NewTextHandler(io.Discard, nil))})
	serverReadOK(t, err)
	t.Cleanup(server.BeginDrain)
	for _, surface := range []string{"CLI", "REST", "MCP"} {
		t.Run(surface, func(t *testing.T) {
			for _, tc := range []struct {
				priority, state, view string
				want                  []int64
			}{
				{want: []int64{ids["high"], ids["medium"], ids["low"], active.ID}},
				{priority: "backlog", want: []int64{ids["backlog"], active.ID}},
				{priority: "high,backlog", want: []int64{ids["high"], ids["backlog"], active.ID}},
				{priority: "high", want: []int64{ids["high"]}},
				{priority: "backlog", view: "open", want: []int64{active.ID}},
				{priority: "backlog", view: "in-progress", want: []int64{active.ID}},
				{priority: "backlog", view: "idle"},
				{priority: "backlog", state: "closed"},
				{priority: "backlog", view: "backlog", want: []int64{ids["backlog"]}},
				{priority: "backlog", state: "all", want: []int64{ids["backlog"], active.ID}},
				{priority: "high,backlog", state: "all", want: []int64{ids["high"], ids["backlog"], active.ID}},
				{priority: "none", state: "all", want: []int64{ids["backlog"]}},
			} {
				t.Run(tc.priority+"/"+tc.state+"/"+tc.view, func(t *testing.T) {
					q := apicontract.IssueListArgs{Priority: tc.priority, State: tc.state, View: tc.view}
					var raw []byte
					if surface == "CLI" {
						raw = backlogFilterCLI(t, svc.Bindings(), q)
					} else {
						raw = backlogFilterHTTP(t, server, surface, q)
					}
					assertBacklogFilterPage(t, raw, tc.want)
				})
			}
		})
	}
}

func backlogFilterHTTP(t *testing.T, server *api.Server, surface string, q apicontract.IssueListArgs) []byte {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/issues?priority="+q.Priority+"&state="+q.State+"&view="+q.View, nil)
	if surface == "MCP" {
		wire := inlinePatchWire(t, "issue_list", q, json.RawMessage(`1`))
		req = httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(wire))
		req.Header.Set("Content-Type", "application/json")
		var request apicontract.MCPRequest
		serverReadOK(t, json.Unmarshal(wire, &request))
		for name, values := range request.Headers() {
			req.Header[name] = values
		}
	}
	req.Header.Set("Authorization", "Bearer valid")
	reply := httptest.NewRecorder()
	server.Handler().ServeHTTP(reply, req)
	if reply.Code != http.StatusOK {
		t.Fatal(reply.Code, reply.Body.String())
	}
	if surface == "MCP" {
		payload, refused, _, err := apicontract.ToolPayloadForID(reply.Body.Bytes(), json.RawMessage(`1`))
		if err != nil || refused {
			t.Fatal("MCP refused", reply.Body.String(), err)
		}
		return payload
	}
	return reply.Body.Bytes()
}

func backlogFilterCLI(t *testing.T, bindings apicontract.Bindings, q apicontract.IssueListArgs) []byte {
	t.Helper()
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "worker", AuthMethod: "key", Fingerprint: "bench", Scope: []string{"origin"}}, CredentialID: "bench"}
	app, out, diagnostic := fixtureCaller(t, bindings, caller)
	args := []string{"issue", "list", "--json"}
	for _, flag := range []struct{ name, value string }{{"priority", q.Priority}, {"state", q.State}, {"view", q.View}} {
		if flag.value != "" {
			args = append(args, "--"+flag.name, flag.value)
		}
	}
	if app.run(t.Context(), args) != 0 {
		t.Fatal(diagnostic.String())
	}
	return out.Bytes()
}

func assertBacklogFilterPage(t *testing.T, raw []byte, want []int64) {
	t.Helper()
	var page apicontract.IssuePage
	serverReadOK(t, json.Unmarshal(raw, &page))
	got := []int64{}
	for _, row := range page.Issues {
		got = append(got, row.ID)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) || page.Total != len(want) {
		t.Fatalf("got IDs %v total %d; want %v", got, page.Total, want)
	}
}
