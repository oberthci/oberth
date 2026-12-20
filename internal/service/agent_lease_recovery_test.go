package service_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestAgentLeaseIdleRootRecovers(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	t.Setenv("OBERTH_AGENT", "root")
	h := &leaseWire{Handler: handler}
	peer := startBookingBridge(t, h, "openai", false)
	issue := createTask(t, p, "origin", "Root claim")
	peer.tool(t, "issue_lock", map[string]any{"id": issue.ID}, "")
	p.f.offset.Add(int64(16 * time.Minute))
	peer.tool(t, "issue_append", map[string]any{"id": issue.ID, "text": "One note"}, "")
	leases := h.check(t, 2, 0)
	if leases[0].id == leases[1].id {
		t.Fatal("idle root reused the ended lease ID")
	}
	assertAgentLeaseExpired(t, handler, leases[0].token)
	assertRootAppendLease(t, p, leases[1].id)
	p.f.offset.Add(int64(16 * time.Minute))
	peer.close(t)
	leases = h.check(t, 3, 0)
	assertAgentLeaseExpired(t, handler, leases[2].token)
	if issueBookingDetail(t, handler, issue.ID).Lock != nil {
		t.Fatal("closing the idle bridge left its issue claimed")
	}
}

func assertRootAppendLease(t *testing.T, p *peopleFixture, leaseID string) {
	t.Helper()
	records, err := p.state.AdministrativeAudit(t.Context(), nil, stateport.AdministrativeFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, r := range records {
		if r.Action == "issue.update" {
			count++
			var detail struct{ Lease model.AgentLeaseAttribution }
			if json.Unmarshal([]byte(r.Details), &detail) != nil || detail.Lease.ID != leaseID {
				t.Fatal("append was not attributed to the renewed root")
			}
		}
	}
	if count != 1 {
		t.Fatalf("append audit rows = %d, want 1", count)
	}
}

func TestAgentLeaseIdleChildRecovers(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	t.Setenv("OBERTH_AGENT", "root")
	h := &leaseWire{Handler: handler}
	peer := startBookingBridge(t, h, "openai", false)
	params := map[string]any{"_meta": map[string]string{apicontract.ClientAgentMeta: "worker"}}
	leaseOK(t, peer.call(t, "ping", params))
	for range 2 {
		p.f.offset.Add(int64(10 * time.Minute))
		leaseOK(t, peer.call(t, "ping", nil))
	}
	leaseOK(t, peer.call(t, "ping", params))
	leases := h.check(t, 3, 5)
	h.checkUsed(t, 1, 0, 0, 1, 2)
	if leases[1].id == leases[2].id {
		t.Fatal("idle child reused the ended lease ID")
	}
	assertAgentLeaseExpired(t, handler, leases[1].token)
	peer.close(t)
}

type lostBookingReply struct {
	bookingTransport
	dropAt, seen int
}

func (rt *lostBookingReply) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := rt.bookingTransport.RoundTrip(req)
	if err == nil && resp.Header.Get(apicontract.AgentLeaseIDHeader) != "" {
		rt.seen++
		if rt.seen == rt.dropAt {
			_ = resp.Body.Close()
			return nil, errors.New("registration response lost")
		}
	}
	return resp, err
}

func TestAgentLeaseLostBookingReply(t *testing.T) {
	for _, target := range []string{"root", "child"} {
		t.Run(target, func(t *testing.T) {
			_, handler, _ := agentBookingAPI(t)
			t.Setenv("OBERTH_AGENT", "root")
			h := &leaseWire{Handler: handler}
			rt := &lostBookingReply{bookingTransport: bookingTransport{Handler: h}, dropAt: 1}
			if target == "child" {
				rt.dropAt = 2
			}
			peer := openBookingBridgeTransport(t, rt)
			var book func() map[string]json.RawMessage
			if target == "root" {
				book = func() map[string]json.RawMessage { return peer.initialize(t, "openai") }
			} else {
				peer.requireInitialized(t, "openai")
				params := map[string]any{"_meta": map[string]string{apicontract.ClientAgentMeta: "worker"}}
				book = func() map[string]json.RawMessage { return peer.call(t, "ping", params) }
			}
			if book()["error"] == nil {
				t.Fatal("missing registration response was reported as success")
			}
			leaseOK(t, book())
			calls := rt.dropAt - 1
			leases := h.check(t, rt.dropAt+1, calls)
			assertAgentLeaseExpired(t, handler, leases[rt.dropAt-1].token)
			if got := leaseRPC(handler, leases[rt.dropAt].token, "ping", nil).Code; got != http.StatusOK {
				t.Fatalf("replacement token: HTTP %d", got)
			}
			peer.close(t)
		})
	}
}

func TestAgentLeaseConcurrentFirstCalls(t *testing.T) {
	_, handler, _ := agentBookingAPI(t)
	t.Setenv("OBERTH_AGENT", "root")
	h := &leaseWire{Handler: handler}
	peer := openBookingBridge(t, h, false)
	meta := apicontract.ClientMetadata()
	peer.send(t, "tools/list", map[string]any{"_meta": meta})
	peer.send(t, "tools/call", map[string]any{"name": "run_list", "arguments": map[string]any{}, "_meta": meta})
	leaseOK(t, peer.receive(t))
	leaseOK(t, peer.receive(t))
	h.check(t, 1, 0)
	peer.close(t)
}

func TestAgentLeaseIssueArgumentSelectsChild(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	t.Setenv("OBERTH_AGENT", "root")
	h := &leaseWire{Handler: handler}
	peer := startBookingBridge(t, h, "openai", false)
	issue := createTask(t, p, "origin", "Label check")
	args := map[string]any{"id": issue.ID, "agent": "helper"}
	peer.tool(t, "issue_lock", args, "")
	peer.tool(t, "issue_lock", args, "")
	claim := issueBookingDetail(t, h, issue.ID).Lock
	want := h.check(t, 2, 0)[1]
	lease, err := p.state.AgentLeaseByToken(t.Context(), apicontract.SecretDigest(want.token), p.f.c.Now())
	if err != nil || lease.Bridge == "" || lease.ID != want.id || lease.Label.Agent != "helper" ||
		claim == nil || claim.Agent != lease.Label.Agent || claim.Host != lease.Label.Host {
		t.Fatal("issue claim and child lease must use the helper’s label", err)
	}
	peer.close(t)
}

func TestAgentLeaseExitReleasesChildClaims(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	t.Setenv("OBERTH_AGENT", "root")
	peer := startBookingBridge(t, handler, "openai", false)
	other := startBookingBridge(t, handler, "openai", false)
	childIssue := createTask(t, p, "origin", "Child claim")
	activeIssue := createTask(t, p, "origin", "Active child claim")
	otherIssue := createTask(t, p, "origin", "Other bridge claim")
	peer.tool(t, "issue_lock", map[string]any{"id": childIssue.ID}, "worker")
	other.tool(t, "issue_lock", map[string]any{"id": otherIssue.ID}, "worker")
	p.f.offset.Add(int64(10 * time.Minute))
	peer.tool(t, "issue_lock", map[string]any{"id": activeIssue.ID}, "active-worker")
	leaseOK(t, other.call(t, "ping", nil))
	p.f.offset.Add(int64(10 * time.Minute))
	peer.close(t)
	for _, id := range []int64{childIssue.ID, activeIssue.ID} {
		if issueBookingDetail(t, handler, id).Lock != nil {
			t.Fatalf("bridge exit left child issue %d claimed", id)
		}
	}
	if issueBookingDetail(t, handler, otherIssue.ID).Lock == nil {
		t.Fatal("bridge exit released another bridge's issue")
	}
	other.close(t)
}

func TestAgentLeaseBackgroundReadsDoNotRenew(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	t.Setenv("OBERTH_AGENT", "root")
	footerDone := make(chan int, 1)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Mcp-Method") == "tools/call" {
			result := leaseRPCRecorder(w)
			handler.ServeHTTP(result, r)
			footerDone <- result.status
			return
		}
		handler.ServeHTTP(w, r)
	})
	peer := startBookingBridge(t, h, "openai", false)
	leaseOK(t, peer.call(t, "ping", nil))
	last := p.f.c.Now()
	p.f.offset.Add(int64(10 * time.Minute))
	observer := map[string]any{"_meta": map[string]bool{apicontract.ObserverMeta: true}}
	leaseOK(t, peer.call(t, "ping", observer))
	leaseOK(t, peer.call(t, "resources/read", map[string]any{"uri": "ui://oberth/runs"}))
	if got := <-footerDone; got != http.StatusOK {
		t.Fatalf("leased footer read: HTTP %d", got)
	}
	rows, err := p.state.LiveAgentLeases(t.Context(), p.f.c.Now())
	if err != nil || len(rows) != 1 || rows[0].Action.Operation != "ping" || !rows[0].Action.At.Equal(last) {
		t.Fatalf("background read changed last action or presence: %d rows, %v", len(rows), err)
	}
	p.f.offset.Add(int64(6 * time.Minute))
	if peer.call(t, "ping", observer)["error"] == nil {
		t.Fatal("observer rebooked the expired lease")
	}
	rows, err = p.state.LiveAgentLeases(t.Context(), p.f.c.Now())
	if err != nil || len(rows) != 0 {
		t.Fatalf("background read kept %d leases live: %v", len(rows), err)
	}
	peer.close(t)
}

type leaseStatusRecorder struct {
	http.ResponseWriter
	status int
}

func leaseRPCRecorder(w http.ResponseWriter) *leaseStatusRecorder {
	return &leaseStatusRecorder{ResponseWriter: w, status: http.StatusOK}
}

func (w *leaseStatusRecorder) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (p *bookingBridge) tool(t *testing.T, tool string, args map[string]any, label string) {
	t.Helper()
	params := map[string]any{"name": tool, "arguments": args}
	if label != "" {
		params["_meta"] = map[string]string{apicontract.ClientAgentMeta: label}
	}
	leaseOK(t, p.call(t, "tools/call", params))
}

func leaseOK(t *testing.T, reply map[string]json.RawMessage) {
	t.Helper()
	if reply["error"] != nil || reply["result"] == nil || bytes.Contains(reply["result"], []byte(`"isError":true`)) {
		t.Fatalf("expected successful MCP reply: %s %s", reply["error"], reply["result"])
	}
}
