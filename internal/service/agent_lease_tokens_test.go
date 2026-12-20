package service_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type observedLease struct{ id, token string }

type leaseWire struct {
	http.Handler
	mu     sync.Mutex
	issued []observedLease
	used   []string
}

func (h *leaseWire) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.Handler.ServeHTTP(w, r)
	h.mu.Lock()
	defer h.mu.Unlock()
	if id := w.Header().Get(apicontract.AgentLeaseIDHeader); id != "" {
		h.issued = append(h.issued, observedLease{id, w.Header().Get(apicontract.AgentLeaseHeader)})
	}
	if r.Header.Get("Mcp-Method") == "ping" {
		h.used = append(h.used, r.Header.Get(apicontract.AgentLeaseHeader))
	}
}

func (h *leaseWire) check(t *testing.T, registrations, calls int) []observedLease {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.issued) != registrations || len(h.used) != calls {
		t.Fatalf("registrations = %d, token-bearing pings = %d", len(h.issued), len(h.used))
	}
	return append([]observedLease(nil), h.issued...)
}

func (h *leaseWire) checkUsed(t *testing.T, order ...int) {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	for i, index := range order {
		if h.used[i] != h.issued[index].token {
			t.Fatalf("ping %d did not use registration %d", i, index)
		}
	}
}

func TestAgentLeaseTokenLifecycle(t *testing.T) {
	for _, crashed := range []bool{false, true} {
		t.Run(strconv.FormatBool(crashed), func(t *testing.T) {
			p, handler, _ := agentBookingAPI(t)
			t.Setenv("OBERTH_AGENT", "root")
			h := &leaseWire{Handler: handler}
			peer := openBookingBridge(t, h, crashed)
			registered := peer.initialize(t, "openai")
			lease := h.check(t, 1, 0)[0]
			if lease.token == "" || lease.id == lease.token || registered["result"] == nil ||
				bytes.Contains(registered["result"], []byte(lease.token)) {
				t.Fatal("wire registration must return a distinct token confined to HTTP")
			}
			// A bare uplink request marked as bridge traffic is not admitted.
			if got := leaseRPC(handler, apicontract.AgentLeaseRegister, "ping", nil).Code; got != http.StatusUnauthorized {
				t.Fatalf("unregistered bridge ping: HTTP %d", got)
			}
			p.f.offset.Add(int64(14 * time.Minute))
			if peer.call(t, "ping", nil)["error"] != nil {
				t.Fatal("bridge ping failed before TTL")
			}
			h.check(t, 1, 1)
			h.checkUsed(t, 0)
			p.f.offset.Add(int64(14 * time.Minute))
			if got := leaseRPC(handler, lease.token, "test/unknown", nil).Code; got != http.StatusNotFound {
				t.Fatalf("lease did not renew or dispatch unknown method: HTTP %d", got)
			}
			peer.close(t)
			want := http.StatusUnauthorized
			if crashed {
				want = http.StatusNotFound
			}
			if got := leaseRPC(handler, lease.token, "test/unknown", nil).Code; got != want {
				t.Fatalf("bridge close or crash: HTTP %d, want %d", got, want)
			}
			p.f.offset.Add(int64(time.Minute))
			assertAgentLeaseExpired(t, handler, lease.token)
		})
	}
}

func assertAgentLeaseExpired(t *testing.T, handler http.Handler, token string) {
	t.Helper()
	if got := leaseRPC(handler, token, "test/unknown", nil).Code; got != http.StatusUnauthorized {
		t.Fatalf("expired token reached RPC dispatch: HTTP %d", got)
	}
	if got := leaseRPC(handler, token, "ping", nil).Code; got != http.StatusUnauthorized {
		t.Fatalf("expired token reached ping: HTTP %d", got)
	}
	if got := leaseLogRequest(handler, token, "/api/runs/12345678/logs").Code; got != http.StatusUnauthorized {
		t.Fatalf("expired token reached HTTP logs: HTTP %d", got)
	}
}

func TestAgentLeaseChildrenStayUnderBridge(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	t.Setenv("OBERTH_AGENT", "root")
	h := &leaseWire{Handler: handler}
	peer := startBookingBridge(t, h, "openai", false)
	for i, label := range []string{"worker-a", "worker-b", "worker-a", "root"} {
		if i == 2 {
			p.f.offset.Add(int64(14 * time.Minute))
		}
		if i == 3 {
			p.f.offset.Add(int64(2 * time.Minute))
		}
		params := map[string]any{"_meta": map[string]string{apicontract.ClientAgentMeta: label}}
		if peer.call(t, "ping", params)["error"] != nil {
			t.Fatalf("ping for %s failed", label)
		}
	}
	leases := h.check(t, 3, 4)
	h.checkUsed(t, 1, 2, 1, 0)
	if leases[0].id == leases[1].id || leases[1].id == leases[2].id || leases[0].id == leases[2].id {
		t.Fatal("subagents shared a lease")
	}
	rows, err := p.state.LiveAgentLeases(t.Context(), p.f.c.Now())
	if err != nil || len(rows) != 2 {
		t.Fatalf("active child should keep the bridge alive while unused child expires: %d %v", len(rows), err)
	}
	peer.close(t)
	for _, lease := range leases {
		if got := leaseRPC(handler, lease.token, "ping", nil).Code; got != http.StatusUnauthorized {
			t.Fatalf("bridge close left a token live: HTTP %d", got)
		}
	}
}

func TestAgentLeaseTokenRights(t *testing.T) {
	_, handler, auth := agentBookingAPI(t)
	t.Setenv("OBERTH_AGENT", "root")
	h := &leaseWire{Handler: handler}
	peer := startBookingBridge(t, h, "openai", false)
	lease := h.check(t, 1, 0)[0]
	plain := leaseRPC(handler, "", "tools/list", nil).Body.Bytes()
	scoped := leaseRPC(handler, lease.token, "tools/list", nil).Body.Bytes()
	if !bytes.Contains(plain, []byte(`"name":"client_renew"`)) ||
		bytes.Contains(scoped, []byte(`"name":"client_renew"`)) ||
		!bytes.Contains(scoped, []byte(`"name":"run_logs"`)) {
		t.Fatal("lease must retain run access and omit credential renewal")
	}
	blocked := leaseRPC(handler, lease.token, "tools/call", map[string]any{
		"name": "client_renew", "arguments": map[string]string{"csr": "unused"},
	})
	if !bytes.Contains(blocked.Body.Bytes(), []byte(`"isError":true`)) {
		t.Fatal("lease could invoke credential renewal")
	}
	withoutUplink := httptest.NewRequest(http.MethodGet, "/api/runs/12345678/logs", nil)
	withoutUplink.Header.Set(apicontract.AgentLeaseHeader, lease.token)
	unauthorized := httptest.NewRecorder()
	handler.ServeHTTP(unauthorized, withoutUplink)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("lease token without its uplink: HTTP %d", unauthorized.Code)
	}
	current := bookingCaller()
	current.CredentialID = "another-uplink-credential"
	auth.Set(current, nil)
	if got := leaseRPC(handler, lease.token, "ping", nil).Code; got != http.StatusUnauthorized {
		t.Fatalf("another credential replayed a lease: HTTP %d", got)
	}
	current = bookingCaller()
	current.Actor.Scope = []string{"mirror"}
	auth.Set(current, nil)
	if got := leaseRPC(handler, lease.token, "ping", nil).Code; got != http.StatusUnauthorized {
		t.Fatalf("changed uplink scope admitted a lease: HTTP %d", got)
	}
	auth.Set(bookingCaller(), nil)
	peer.close(t)
}

func TestAgentLeaseHistoryUsesRegisteredLabel(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	issue := createTask(t, p, "origin", "audited task")
	run := p.f.seed(stepmodel.RunPassed)
	p.f.holds.PatchFunc = func(context.Context, stateport.Run, apicontract.RunPatchArgs) (apicontract.RunPatch, error) {
		return apicontract.RunPatch{Available: true, Complete: true, Files: []string{"fixture.txt"}}, nil
	}
	t.Setenv("OBERTH_AGENT", "root")
	t.Setenv("OBERTH_ISSUE", strconv.FormatInt(issue.ID, 10))
	h := &leaseWire{Handler: handler}
	peer := startBookingBridge(t, h, "openai", false)
	meta := map[string]string{apicontract.ClientAgentMeta: "worker-a"}
	leaseHistoryTool(t, peer, "issue_lock", map[string]any{"id": issue.ID, "agent": "spoofed"}, meta)
	leaseHistoryTool(t, peer, "issue_append", map[string]any{"id": issue.ID, "text": "Test note"}, meta)
	leaseHistoryTool(t, peer, "run_logs", map[string]any{"id": run.ID}, meta)
	leaseHistoryTool(t, peer, "run_patch", map[string]any{"id": run.ID[:8]}, meta)
	if locked := issueBookingDetail(t, handler, issue.ID); locked.Lock == nil || locked.Lock.Agent != "worker-a" {
		t.Fatal("issue lock did not use the registered label")
	}
	lease := h.check(t, 2, 0)[1]
	if w := leaseLogRequest(handler, lease.token, "/api/runs/"+run.ID+"/logs"); w.Code != http.StatusOK {
		t.Fatalf("leased HTTP log read: HTTP %d", w.Code)
	}
	peer.close(t)
	assertLeaseHistory(t, p, lease, issue.ID)
}

func leaseHistoryTool(t *testing.T, peer *bookingBridge, tool string, args map[string]any, meta map[string]string) {
	t.Helper()
	reply := peer.call(t, "tools/call", map[string]any{"name": tool, "arguments": args, "_meta": meta})
	if reply["error"] != nil || reply["result"] == nil || bytes.Contains(reply["result"], []byte(`"isError":true`)) {
		t.Fatalf("%s failed: %s %s", tool, reply["result"], reply["error"])
	}
}

func assertLeaseHistory(t *testing.T, p *peopleFixture, lease observedLease, issue int64) {
	t.Helper()
	records, err := p.state.AdministrativeAudit(t.Context(), nil, stateport.AdministrativeFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"issue.lock": 1, "issue.update": 1, "run.logs": 2, "run.patch": 1}
	for _, r := range records {
		if _, ok := want[r.Action]; !ok {
			continue
		}
		var details struct{ Lease model.AgentLeaseAttribution }
		if err := json.Unmarshal([]byte(r.Details), &details); err != nil ||
			r.Actor != bookingCaller().Actor.Identity || details.Lease != (model.AgentLeaseAttribution{
			ID: lease.id, Agent: "worker-a", Issue: issue, Host: details.Lease.Host,
		}) || bytes.Contains([]byte(r.Details), []byte(lease.token)) ||
			r.ResourceType == "run" && r.ResourceID != runID {
			t.Fatalf("%s lost server-verified attribution", r.Action)
		}
		want[r.Action]--
	}
	for action, remaining := range want {
		if remaining != 0 {
			t.Errorf("%s audit count differs by %d", action, remaining)
		}
	}
}

func leaseRPC(handler http.Handler, token, method string, params map[string]any) *httptest.ResponseRecorder {
	if params == nil {
		params = map[string]any{}
	}
	params["_meta"] = apicontract.ClientMetadata()
	raw, _ := json.Marshal(params)
	wire := apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: method, Params: raw}
	body, _ := json.Marshal(wire)
	r := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	r.Header = wire.Headers()
	r.Header.Set("Content-Type", "application/json")
	return sendLeaseRequest(handler, token, r)
}

func leaseLogRequest(handler http.Handler, token, path string) *httptest.ResponseRecorder {
	return sendLeaseRequest(handler, token, httptest.NewRequest(http.MethodGet, path, nil))
}

func sendLeaseRequest(handler http.Handler, token string, r *http.Request) *httptest.ResponseRecorder {
	r.Header.Set("Authorization", "Bearer valid")
	if token != "" {
		r.Header.Set(apicontract.AgentLeaseHeader, token)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}
