package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestMCPCallsExposeOnlyMemoryPresence(t *testing.T) {
	var calls uint64
	var now func() time.Time
	f := setup(t, func(config *api.Config, b *apicontract.Bindings) {
		now = config.Runtime.Now
		b.IssueList.Handler = apicontract.HandlerFunc[apicontract.IssueListArgs, apicontract.IssuePage](func(ctx context.Context, c apicontract.Caller, _ apicontract.IssueListArgs) (apicontract.Call[apicontract.IssuePage], error) {
			return func(ctx context.Context) (apicontract.IssuePage, error) {
				p := apicontract.Presence(ctx)
				if p == nil {
					t.Fatal("transport presence missing")
				}
				// Use the latest call's own timestamp; the fixture clock is injected.
				agents := p.Online(c.Actor, now())
				last := p.LastCall(c.Actor, c.Actor.Identity, "", now())
				if last != nil {
					calls = last.Calls
				}
				return apicontract.IssuePage{Agents: &agents}, nil
			}, nil
		})
	})
	for range 2 {
		assertSuccess(t, rpc(f, "issue_list", map[string]any{}))
		if calls != 0 {
			t.Fatal("standalone CLI counted as an agent")
		}
	}
	for i := range 2 {
		params, _ := json.Marshal(map[string]any{"name": "issue_list", "arguments": map[string]any{}, "_meta": map[string]any{apicontract.AdviceFormatMeta: apicontract.AdviceFormat, apicontract.ProtocolVersionMeta: apicontract.ProtocolVersion, apicontract.ClientCapabilitiesMeta: map[string]any{}, apicontract.LeaseSessionMeta: "bridge-session-0001", apicontract.ClientAgentMeta: "lane", apicontract.ClientInfoMeta: map[string]string{"name": "Claude Code", "version": "1"}}})
		wire := apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage(`"bridge"`), Method: "tools/call", Params: params}
		raw, _ := json.Marshal(wire)
		r := httptest.NewRequest("POST", "/mcp", bytes.NewReader(raw))
		r.Header = wire.Headers()
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer valid")
		r.RemoteAddr = "192.0.2.1:" + fmt.Sprint(50000+i)
		w := httptest.NewRecorder()
		f.server.Handler().ServeHTTP(w, r)
		assertSuccess(t, w)
		if strings.Contains(w.Body.String(), "by_actor") || !strings.Contains(w.Body.String(), `"claude":1`) {
			t.Fatal(w.Body.String())
		}
		if calls != uint64(i+1) {
			t.Fatal(calls)
		}
	}
}

func TestMCPHostSeparatesPresenceAndDerivesVendor(t *testing.T) {
	f := setup(t, func(config *api.Config, b *apicontract.Bindings) {
		b.IssueList.Handler = apicontract.HandlerFunc[apicontract.IssueListArgs, apicontract.IssuePage](func(ctx context.Context, c apicontract.Caller, _ apicontract.IssueListArgs) (apicontract.Call[apicontract.IssuePage], error) {
			if c.AgentVendor != "claude" {
				t.Fatal("vendor not derived from clientInfo", c.AgentVendor)
			}
			return func(ctx context.Context) (apicontract.IssuePage, error) {
				agents := apicontract.Presence(ctx).Online(c.Actor, config.Runtime.Now())
				return apicontract.IssuePage{Agents: &agents}, nil
			}, nil
		})
	})
	for i, host := range []string{"laptop", "builder", "laptop"} {
		meta := apicontract.ClientMetadata()
		meta[apicontract.ClientInfoMeta] = json.RawMessage(`{"name":"Claude Code","version":"1"}`)
		meta[apicontract.ClientHostMeta], _ = json.Marshal(host)
		meta[apicontract.LeaseSessionMeta], _ = json.Marshal("bridge-session-" + host)
		meta[apicontract.ClientAgentMeta] = json.RawMessage(`"lane"`)
		params, _ := json.Marshal(map[string]any{"name": "issue_list", "arguments": map[string]any{}, "_meta": meta})
		wire := apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tools/call", Params: params}
		raw, _ := json.Marshal(wire)
		r := httptest.NewRequest("POST", "/mcp", bytes.NewReader(raw))
		r.Header = wire.Headers()
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer valid")
		r.RemoteAddr = "192.0.2.1:42"
		w := httptest.NewRecorder()
		f.server.Handler().ServeHTTP(w, r)
		assertSuccess(t, w)
		if !strings.Contains(w.Body.String(), fmt.Sprintf(`"claude":%d`, min(i+1, 2))) {
			t.Fatal(w.Body.String())
		}
	}
}

func TestCLIAgentCredentialRecordsPresence(t *testing.T) {
	var online int
	f := setup(t, func(config *api.Config, b *apicontract.Bindings) {
		b.IssueLock.Handler = apicontract.HandlerFunc[apicontract.IssueLockArgs, model.IssueLock](func(ctx context.Context, c apicontract.Caller, _ apicontract.IssueLockArgs) (apicontract.Call[model.IssueLock], error) {
			online = apicontract.Presence(ctx).Online(c.Actor, config.Runtime.Now()).Count
			return func(context.Context) (model.IssueLock, error) { return model.IssueLock{}, nil }, nil
		})
	})
	c := admin()
	c.Actor.Admin = false
	c.Actor.Kind = "agent"
	f.auth.Set(c, nil)
	assertSuccess(t, rpc(f, "issue_lock", map[string]any{"id": 1}))
	if online != 0 {
		t.Fatalf("CLI agent online = %d, want 0 without a lease", online)
	}
}

func TestAttributionDoesNotChangeAuthority(t *testing.T) {
	for _, label := range []string{"", "operator", "other-pusher"} {
		t.Run(label, func(t *testing.T) {
			f := setup(t, nil)
			who := admin()
			who.Actor.Admin, who.Actor.Kind = false, "agent"
			who.Actor.Scope = []string{":push", "origin/team/widget"}
			f.auth.Set(who, nil)
			meta := apicontract.ClientMetadata()
			meta[apicontract.ClientAgentMeta], _ = json.Marshal(label)
			meta[apicontract.ClientHostMeta] = json.RawMessage(`"box"`)
			meta[apicontract.LeaseSessionMeta] = json.RawMessage(`"bridge-session-0001"`)
			call := func(tool string) *httptest.ResponseRecorder {
				params, _ := json.Marshal(map[string]any{"name": tool, "arguments": map[string]any{"id": "12345678"}, "_meta": meta})
				wire := apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tools/call", Params: params}
				raw, _ := json.Marshal(wire)
				r := httptest.NewRequest("POST", "/mcp", bytes.NewReader(raw))
				r.Header = wire.Headers()
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set("Authorization", "Bearer valid")
				w := httptest.NewRecorder()
				f.server.Handler().ServeHTTP(w, r)
				return w
			}
			assertSuccess(t, call("run_get"))
			_, callers, calls := f.bindings.RunGet.Handler.(*fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]).Observed()
			if calls != 1 || !reflect.DeepEqual(callers[0].Actor, who.Actor) || callers[0].CredentialID != who.CredentialID {
				t.Fatal("label changed authenticated identity", callers)
			}
			if w := call("run_rerun"); !strings.Contains(w.Body.String(), `"isError":true`) {
				t.Fatal("label granted authority", w.Body.String())
			}
			_, _, mutations := f.bindings.RunRerun.Handler.(*fake.Handler[apicontract.RunRerunArgs, apicontract.Receipt]).Observed()
			if mutations != 0 {
				t.Fatal("forbidden mutation reached handler")
			}
		})
	}
}
