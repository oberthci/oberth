package service_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

type leaseMCP struct {
	t      *testing.T
	p      *peopleFixture
	server *api.Server
}

func newLeaseMCP(t *testing.T, p *peopleFixture) *leaseMCP {
	t.Helper()
	return leaseMCPFor(t, p, workerCaller())
}

func leaseMCPFor(t *testing.T, p *peopleFixture, holder apicontract.Caller) *leaseMCP {
	t.Helper()
	holder.CredentialID = "lease-credential"
	registry, err := api.Builtin(p.f.s.Bindings())
	if err != nil {
		t.Fatal(err)
	}
	runtime := apifake.NewClock().Runtime()
	runtime.Now = p.f.c.Now
	server, err := api.New(api.Config{IssueSessions: p.state, Auth: apifake.NewAuth(holder), Registry: registry, Views: p.f.s.Views(), Runtime: runtime, Classify: publicerr.Classify, FailureLog: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.BeginDrain)
	return &leaseMCP{t, p, server}
}

func (m *leaseMCP) call(tool string, args any) json.RawMessage {
	m.t.Helper()
	return m.callWithMetadata(tool, args, apicontract.ClientMetadata())
}

func (m *leaseMCP) callWithMetadata(tool string, args any, meta map[string]json.RawMessage) json.RawMessage {
	m.t.Helper()
	meta[apicontract.LeaseSessionMeta] = json.RawMessage(`"ordinary-bridge-0001"`)
	meta[apicontract.ClientAgentMeta] = json.RawMessage(`"lane"`)
	meta[apicontract.ClientHostMeta] = json.RawMessage(`"node"`)
	params, _ := json.Marshal(map[string]any{"name": tool, "arguments": args, "_meta": meta})
	wire := apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tools/call", Params: params}
	if tool == apicontract.SessionEndMethod {
		wire.Method, wire.ID = tool, nil
	}
	raw, _ := json.Marshal(wire)
	req := httptest.NewRequest("POST", "/mcp", bytes.NewReader(raw))
	req.Header = wire.Headers()
	req.Header.Set("Authorization", "Bearer valid")
	req.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	m.server.Handler().ServeHTTP(response, req)
	if tool == apicontract.SessionEndMethod {
		if response.Code != 202 {
			m.t.Fatal(response.Code, response.Body.String())
		}
		return nil
	}
	if response.Code != 200 || strings.Contains(response.Body.String(), `"isError":true`) {
		m.t.Fatalf("%s failed: %d %s", tool, response.Code, response.Body.String())
	}
	var reply struct {
		Result struct{ StructuredContent json.RawMessage }
	}
	if err := json.Unmarshal(response.Body.Bytes(), &reply); err != nil {
		m.t.Fatal(err)
	}
	return reply.Result.StructuredContent
}

func (m *leaseMCP) claim(id int64) {
	m.t.Helper()
	raw := m.call("issue_lock", apicontract.IssueLockArgs{ID: id, Agent: "lane", Host: "node"})
	var lock model.IssueLock
	if err := json.Unmarshal(raw, &lock); err != nil {
		m.t.Fatal(err)
	}
	if !lock.Live(m.p.f.c.Now()) {
		m.t.Fatalf("MCP reported success with an ended fresh lease: %+v", lock)
	}
}

func TestIdleBridgeFreshClaimThroughMCP(t *testing.T) {
	p := people(t)
	m := newLeaseMCP(t, p)
	first := createTask(t, p, "origin", "initial work")
	m.claim(first.ID)
	p.f.offset.Add(int64(model.IssueLeaseDuration + time.Minute))
	fresh := createTask(t, p, "origin", "fresh work after idle")
	m.claim(fresh.ID)
	var page apicontract.IssuePage
	if err := json.Unmarshal(m.call("issue_list", apicontract.IssueListArgs{View: "in-progress"}), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Issues) != 1 || page.Issues[0].ID != fresh.ID {
		t.Fatal("working count includes ended work", page)
	}
	var old model.Issue
	if err := json.Unmarshal(m.call("issue_get", apicontract.IssueGetArgs{ID: first.ID}), &old); err != nil {
		t.Fatal(err)
	}
	if old.Lock != nil || old.LastWorker == nil {
		t.Fatal("resumed bridge revived old lease", old)
	}
}

func TestBridgeGenerationSurvivesTransportRestart(t *testing.T) {
	t.Parallel()
	for _, end := range []string{"live", "closed", "idle"} {
		t.Run(end, func(t *testing.T) {
			t.Parallel()
			checkBridgeGenerationRestart(t, end)
		})
	}
}

func checkBridgeGenerationRestart(t *testing.T, end string) {
	p := people(t)
	m := newLeaseMCP(t, p)
	first := createTask(t, p, "origin", "before restart")
	m.claim(first.ID)
	records, err := p.state.LoadIssueSessions(t.Context())
	if err != nil || len(records) != 1 {
		t.Fatal(records, err)
	}
	var original string
	for _, record := range records {
		original = record.Ref
	}
	if end == "closed" {
		m.call(apicontract.SessionEndMethod, nil)
	}
	if end == "idle" {
		p.f.offset.Add(int64(model.IssueLeaseDuration + time.Minute))
	} else {
		p.f.offset.Add(int64(time.Minute))
	}
	m.server.BeginDrain()
	m = newLeaseMCP(t, p)
	fresh := createTask(t, p, "origin", "after restart")
	m.claim(fresh.ID)
	records, err = p.state.LoadIssueSessions(t.Context())
	if err != nil || len(records) != 1 {
		t.Fatal(records, err)
	}
	for _, record := range records {
		if (record.Ref == original) != (end == "live") {
			t.Fatal("restart lost generation distinction", end, record.Ref == original)
		}
	}
}
