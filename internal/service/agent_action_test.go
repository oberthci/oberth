package service_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestAgentActionsPublicAPIAndScopedRoster(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(map[bool]string{false: "fake", true: "store"}[real], func(t *testing.T) { checkAgentActionsAPI(t, real) })
	}
}

func checkAgentActionsAPI(t *testing.T, real bool) {
	t.Helper()
	p := issueUpstreamPeople(t, real)
	issue := createTask(t, p, "origin", "visible task")
	holder := workerCaller()
	holder.CredentialID = "worker-credential"
	holder.Agent, holder.Host = "lane", "node"
	leaseClaim(t, p, holder, apicontract.IssueLockArgs{ID: issue.ID, Agent: holder.Agent, Host: holder.Host})
	bindings := p.f.s.Bindings()
	registry, err := api.Builtin(bindings)
	if err != nil {
		t.Fatal(err)
	}
	clock := apifake.NewClock()
	runtime := clock.Runtime()
	runtime.Now = p.f.c.Now
	server, err := api.New(api.Config{Registry: registry, Views: p.f.s.Views(), Auth: apifake.NewAuth(holder), Runtime: runtime, Classify: publicerr.Classify, Diagnostics: &apifake.Diagnostics{}, FailureLog: slog.New(slog.NewTextHandler(io.Discard, nil)), Observations: apifake.NewObservations(bindings, p.f.c.Now, clock.Nonce)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.BeginDrain)
	f := agentActionFixture{server: server, issue: issue}

	f.check(t, "", "gone", time.Time{})
	at := p.f.c.Now()
	f.call(t, agentActionRequest{"tools/call", json.RawMessage(`"private-request"`), true, "issue_list"})
	f.check(t, "issue_list", "connected", at)
	f.call(t, agentActionRequest{"tools/call", json.RawMessage(`2`), true, "private-token"})
	f.check(t, "issue_list", "connected", at)
	f.call(t, agentActionRequest{apicontract.SessionEndMethod, nil, true, ""})
	f.check(t, "issue_list", "gone", at)
	f.call(t, agentActionRequest{"tools/call", json.RawMessage(`3`), true, "issue_list"})
	p.f.offset.Add(int64(59 * time.Minute))
	leaseClaim(t, p, holder, apicontract.IssueLockArgs{ID: issue.ID, Agent: holder.Agent, Host: holder.Host})
	p.f.offset.Add(int64(time.Minute))
	f.check(t, "issue_list", "gone", at)
	f.call(t, agentActionRequest{"tools/call", json.RawMessage(`4`), false, "issue_list"})
	f.check(t, "issue_list", "gone", p.f.c.Now())
	server.ObservePush(holder.Actor, "lane", "node")
	f.check(t, "git push", "gone", p.f.c.Now())
}

type agentActionFixture struct {
	server *api.Server
	issue  model.Issue
}
type agentActionRequest struct {
	method  string
	id      json.RawMessage
	session bool
	name    string
}

func (f agentActionFixture) check(t *testing.T, operation, state string, at time.Time) {
	t.Helper()
	r := httptest.NewRequest("GET", "/api/issues?workspace=true&limit=1", nil)
	r.Header.Set("Authorization", "Bearer valid")
	w := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, r)
	var page apicontract.IssuePage
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || w.Code != 200 || page.Agents == nil || len(page.Agents.Rows) != 1 {
		t.Fatalf("roster: %d %s %v", w.Code, w.Body.String(), err)
	}
	row := page.Agents.Rows[0]
	facts := struct {
		Agent, Host, State string
		Issues             []int64
	}{row.Agent, row.Host, row.State, row.Issues}
	want := struct {
		Agent, Host, State string
		Issues             []int64
	}{"lane", "node", state, []int64{f.issue.ID}}
	if !reflect.DeepEqual(facts, want) {
		t.Fatalf("row: %+v", row)
	}
	var action *model.AgentAction
	if operation != "" {
		action = &model.AgentAction{Operation: operation, At: at}
	}
	if !reflect.DeepEqual(row.LastAction, action) {
		t.Fatalf("action: %+v, want %+v", row.LastAction, action)
	}
	for _, value := range []string{"private-ref", "private-token", "private-request", "private-session-0001"} {
		if strings.Contains(w.Body.String(), value) {
			t.Fatalf("request data leaked: %s", w.Body.String())
		}
	}
}

func (f agentActionFixture) call(t *testing.T, request agentActionRequest) {
	method, id, session, name := request.method, request.id, request.session, request.name
	t.Helper()
	meta := apicontract.ClientMetadata()
	meta[apicontract.ClientAgentMeta] = json.RawMessage(`"lane"`)
	meta[apicontract.ClientHostMeta] = json.RawMessage(`"node"`)
	if session {
		meta[apicontract.LeaseSessionMeta] = json.RawMessage(`"private-session-0001"`)
	}
	params, _ := json.Marshal(map[string]any{"name": name, "arguments": map[string]any{"query": "private-ref private-token"}, "_meta": meta})
	wire := apicontract.MCPRequest{JSONRPC: "2.0", Method: method, ID: id, Params: params}
	raw, _ := json.Marshal(wire)
	r := httptest.NewRequest("POST", "/mcp", bytes.NewReader(raw))
	r.Header = wire.Headers()
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer valid")
	w := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, r)
	if w.Code >= 500 {
		t.Fatalf("call: %d %s", w.Code, w.Body.String())
	}
}
