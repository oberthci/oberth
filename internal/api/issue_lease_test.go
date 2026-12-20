package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"net/http/httptest"
	"testing"
	"time"
)

func TestIssueLeaseMCPAndHTTPSelectors(t *testing.T) {
	f := setup(t, nil)
	assertSuccess(t, rpc(f, "issue_list", map[string]any{"view": "in-progress", "workspace": true}))
	args, _, _ := f.bindings.IssueList.Handler.(*fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]).Observed()
	if len(args) != 1 || args[0].View != "in-progress" {
		t.Fatal("MCP lost working selector", args)
	}
	assertSuccess(t, request(f, "GET", "/api/issues?view=in-progress&workspace=true", nil))
	args, _, _ = f.bindings.IssueList.Handler.(*fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]).Observed()
	if len(args) != 2 || args[1].View != "in-progress" {
		t.Fatal("HTTP lost working selector", args)
	}
	assertSuccess(t, rpc(f, "issue_lock", map[string]any{"id": 1, "agent": "lane-1", "host": "node", "takeover": true, "reason": "review"}))
	locks, _, _ := f.bindings.IssueLock.Handler.(*fake.Handler[apicontract.IssueLockArgs, model.IssueLock]).Observed()
	if len(locks) != 1 || locks[0].Agent != "lane-1" || locks[0].Host != "node" || !locks[0].Takeover {
		t.Fatal("MCP lost session takeover", locks)
	}
}

func TestIssueLeaseMCPEndIsObservedOnNextAccess(t *testing.T) {
	var ref string
	var ended bool
	f := setup(t, func(config *api.Config, b *apicontract.Bindings) {
		b.IssueLock.Handler = apicontract.HandlerFunc[apicontract.IssueLockArgs, model.IssueLock](func(_ context.Context, c apicontract.Caller, _ apicontract.IssueLockArgs) (apicontract.Call[model.IssueLock], error) {
			ref = c.LeaseSession
			return func(context.Context) (model.IssueLock, error) { return model.IssueLock{}, nil }, nil
		})
		b.IssueList.Handler = apicontract.HandlerFunc[apicontract.IssueListArgs, apicontract.IssuePage](func(_ context.Context, _ apicontract.Caller, _ apicontract.IssueListArgs) (apicontract.Call[apicontract.IssuePage], error) {
			return func(ctx context.Context) (apicontract.IssuePage, error) {
				lock := model.IssueLock{SessionRef: ref, ExpiresAt: config.Runtime.Now().Add(time.Hour), RunLive: true}
				stateport.ObserveIssueSession(ctx, &lock)
				ended = !lock.Live(config.Runtime.Now())
				return apicontract.IssuePage{}, nil
			}, nil
		})
	})
	assertSuccess(t, leaseSessionRPC(f, apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tools/call", Params: json.RawMessage(`{"name":"issue_lock","arguments":{"id":1}}`)}))
	if ref == "" {
		t.Fatal("session reference lost before typed handler")
	}
	assertSuccess(t, request(f, "GET", "/api/issues", nil))
	if ended {
		t.Fatal("open session ended before close notice")
	}
	reply := leaseSessionRPC(f, apicontract.MCPRequest{JSONRPC: "2.0", Method: apicontract.SessionEndMethod})
	if reply.Code != 202 {
		t.Fatal(reply.Code, reply.Body.String())
	}
	assertSuccess(t, request(f, "GET", "/api/issues", nil))
	if !ended {
		t.Fatal("closed session still live on next read")
	}
}
func leaseSessionRPC(f *fixture, wire apicontract.MCPRequest) *httptest.ResponseRecorder {
	var params map[string]json.RawMessage
	_ = json.Unmarshal(wire.Params, &params)
	if params == nil {
		params = map[string]json.RawMessage{}
	}
	meta := apicontract.ClientMetadata()
	meta[apicontract.LeaseSessionMeta] = json.RawMessage(`"bridge-session-2216"`)
	meta[apicontract.ClientAgentMeta] = json.RawMessage(`"lane"`)
	params["_meta"], _ = json.Marshal(meta)
	wire.Params, _ = json.Marshal(params)
	raw, _ := json.Marshal(wire)
	r := httptest.NewRequest("POST", "/mcp", bytes.NewReader(raw))
	r.Header = wire.Headers()
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer valid")
	w := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, r)
	return w
}

type failedIssueSessions struct{}

func (failedIssueSessions) LoadIssueSessions(context.Context) (map[string]stateport.IssueSessionRecord, error) {
	return nil, nil
}
func (failedIssueSessions) SaveIssueSession(context.Context, string, stateport.IssueSessionRecord, []string) error {
	return publicerr.New(publicerr.Unavailable, "Session storage unavailable.", "Read state after storage recovers.", nil)
}

func TestIssueLeasePersistenceFailureRefusesDispatch(t *testing.T) {
	f := setup(t, func(config *api.Config, _ *apicontract.Bindings) { config.IssueSessions = failedIssueSessions{} })
	reply := leaseSessionRPC(f, apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tools/call", Params: json.RawMessage(`{"name":"issue_lock","arguments":{"id":1}}`)})
	if reply.Code != 503 {
		t.Fatal(reply.Code, reply.Body.String())
	}
	locks, _, _ := f.bindings.IssueLock.Handler.(*fake.Handler[apicontract.IssueLockArgs, model.IssueLock]).Observed()
	if len(locks) != 0 {
		t.Fatal("write dispatched without durable generation", locks)
	}
}
