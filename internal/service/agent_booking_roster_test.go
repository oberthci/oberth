package service_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestStdioAgentLeaseSharedBridgeRoster(t *testing.T) {
	for _, bridge := range []string{"helper-a", "coordinator", ""} {
		t.Run(fmt.Sprintf("bridge=%q", bridge), func(t *testing.T) {
			checkSharedBridgeRoster(t, bridge)
		})
	}
}

func checkSharedBridgeRoster(t *testing.T, bridge string) {
	p, server, auth := agentBookingServer(t)
	handler := server.Handler()
	reader := bookingCaller()
	reader.Actor.Scope = []string{"origin", "mirror"}
	p.f.store.Actors[reader.Actor.Fingerprint] = reader.Actor
	auth.Set(reader, nil)
	first := createTask(t, p, "origin", "first claim")
	second := createTask(t, p, "origin", "second claim")
	third := createTask(t, p, "origin", "another claim for the second helper")
	t.Setenv("OBERTH_AGENT", bridge)
	t.Setenv("OBERTH_ISSUE", strconv.FormatInt(first.ID, 10))
	peer := startBookingBridge(t, handler, "anthropic", true)
	idle := (model.IssueSession{Owner: reader.Actor.Identity, Agent: bridge}).AgentLabel()
	assertSharedBridgeRoster(t, handler, map[string][]int64{idle: {first.ID}})
	claimThroughBooking(t, peer, first.ID, "helper-a")
	claimThroughBooking(t, peer, second.ID, "helper-b")
	claimThroughBooking(t, peer, third.ID, "helper-b")
	unbooked := createTask(t, p, "origin", "unbooked claim")
	leaseClaim(t, p, reader, apicontract.IssueLockArgs{ID: unbooked.ID, Agent: "helper-b", Vendor: "claude"})
	parked := createTask(t, p, "origin", "parked push")
	claimThroughReceive(t, p, parked.ID)
	assertSharedBridgeMCP(t, peer)
	want := map[string][]int64{"helper-a": {first.ID}, "helper-b": {unbooked.ID, third.ID, second.ID}, "push-helper": {parked.ID}}
	assertSharedBridgeRoster(t, handler, want)
	page := issueBookingWire(t, handler, "/api/issues?workspace=true&upstreams=mirror")
	if page.Agents.Count != 1 || page.Agents.ByVendor["claude"] != 1 || len(page.Agents.Rows) != 1 ||
		page.Agents.Rows[0].Agent != idle || len(page.Agents.Rows[0].Issues) != 0 {
		t.Fatalf("scoped reader should see the booking without origin claims: %+v", page.Agents)
	}
	peer.close(t)
	assertSharedBridgeRoster(t, handler, want)
	p.f.offset.Add(int64(stateport.AgentLeaseTTL))
	assertSharedBridgeRoster(t, handler, want) // The claims outlive the bridge.
	p.f.offset.Add(int64(model.IssueLeaseDuration))
	assertSharedBridgeRoster(t, handler, map[string][]int64{})
}

// Every agent with a live lease or claim counts once (#2647).
func TestRosterCountsClaimsWithoutALease(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	first, second := createTask(t, p, "origin", "first push"), createTask(t, p, "origin", "second push")
	claimThroughReceive(t, p, first.ID)
	claimThroughReceive(t, p, second.ID)
	want := map[string][]int64{"push-helper": {second.ID, first.ID}}
	assertSharedBridgeRoster(t, handler, want)
	detail := bookingIssueWire(t, handler, first.ID)
	if detail.Agents == nil || detail.Agents.Count != 1 || len(detail.Agents.Rows) != 0 || detail.Lock == nil {
		t.Fatalf("the issue must count its holder without a connection row: %+v", detail.Agents)
	}
	t.Setenv("OBERTH_AGENT", "push-helper")
	t.Setenv("OBERTH_ISSUE", "")
	peer := startBookingBridge(t, handler, "anthropic", false)
	assertSharedBridgeRoster(t, handler, want) // The same agent, now connected.
	peer.close(t)
	assertSharedBridgeRoster(t, handler, want)
	p.f.offset.Add(int64(model.IssueLeaseDuration))
	assertSharedBridgeRoster(t, handler, map[string][]int64{})
}

func TestIssueListReportsNextScopedAgentExpiry(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	hidden := createTask(t, p, "mirror", "out of scope")
	leaseClaim(t, p, adminCaller(), apicontract.IssueLockArgs{ID: hidden.ID, Agent: "hidden"})
	p.f.offset.Add(int64(time.Second))
	claimed := createTask(t, p, "origin", "off the first page")
	claimThroughReceive(t, p, claimed.ID)
	p.f.offset.Add(int64(2 * time.Second))
	first := createTask(t, p, "origin", "shown on the first page")
	leaseClaim(t, p, bookingCaller(), apicontract.IssueLockArgs{ID: first.ID, Agent: "visible"})
	p.f.offset.Add(int64(model.IssueLeaseDuration - 3250*time.Millisecond))

	check := func(count int, seconds float64) {
		t.Helper()
		var page struct {
			Agents struct {
				Count       int      `json:"count"`
				NextExpiryS *float64 `json:"next_expiry_s"`
			} `json:"agents"`
			Issues []model.Issue `json:"issues"`
		}
		bookingRead(t, handler, "/api/issues?view=open&limit=1&upstreams=origin", &page)
		if count > 0 && (len(page.Issues) != 1 || page.Issues[0].ID != first.ID) {
			t.Fatalf("want only issue %d on the first page: %v", first.ID, page.Issues)
		}
		if page.Agents.Count != count {
			t.Fatalf("agents = %d, want %d", page.Agents.Count, count)
		}
		got := page.Agents.NextExpiryS
		if seconds == 0 {
			if got != nil {
				t.Fatalf("next expiry = %g seconds, want field omitted", *got)
			}
			return
		}
		if got == nil {
			t.Fatalf("next expiry omitted, want %g seconds", seconds)
		}
		if *got != seconds {
			t.Fatalf("next expiry = %g seconds, want %g", *got, seconds)
		}
	}
	check(2, 1.25)

	now := p.f.c.Now()
	start := now.Add(-stateport.AgentLeaseTTL + 500*time.Millisecond)
	lease := stateport.AgentLease{ID: "booking", Key: "booking", Started: start,
		Scope: []string{"origin"}, Vendor: "other", Source: "git",
		Label:  model.IssueSession{Owner: bookingCaller().Actor.Identity, Agent: "booked"},
		Action: model.AgentAction{Operation: "push", At: start}, KeepUntil: now.Add(750 * time.Millisecond)}
	if accepted, err := p.state.BookAgentLease(t.Context(), lease.Key, lease, ""); err != nil || !accepted {
		t.Fatalf("booking failed: accepted=%t error=%v", accepted, err)
	}
	check(3, 0.75)
	p.f.offset.Add(int64(750 * time.Millisecond))
	check(2, 0.5)
	p.f.offset.Add(int64(500 * time.Millisecond))
	check(1, 2)
	p.f.offset.Add(int64(2 * time.Second))
	check(0, 0)
}

func bookingIssueWire(t *testing.T, handler http.Handler, id int64) model.Issue {
	t.Helper()
	r := httptest.NewRequest("GET", fmt.Sprintf("/api/issues/%d", id), nil)
	r.Header.Set("Authorization", "Bearer observer")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	var v model.Issue
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != 200 {
		t.Fatalf("issue read: %d %v", w.Code, err)
	}
	return v
}

func TestStdioAgentLeaseOwnClaimWithoutIssueHint(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	t.Setenv("OBERTH_AGENT", "helper-a")
	t.Setenv("OBERTH_ISSUE", "")
	peer := startBookingBridge(t, handler, "anthropic", false)
	defer peer.close(t)
	issue := createTask(t, p, "origin", "own claim")
	claimThroughBooking(t, peer, issue.ID, "helper-a")
	t.Setenv("OBERTH_AGENT", "idle")
	idle := startBookingBridge(t, handler, "anthropic", false)
	assertSharedBridgeRoster(t, handler, map[string][]int64{"helper-a": {issue.ID}, "idle": nil})
	idle.close(t)
	t.Setenv("OBERTH_AGENT", "helper-a")
}

func TestStdioAgentLeaseHelperExpiresWithClaim(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	issue := createTask(t, p, "origin", "expiring claim")
	t.Setenv("OBERTH_AGENT", "coordinator")
	t.Setenv("OBERTH_ISSUE", "")
	peer := startBookingBridge(t, handler, "anthropic", false)
	claimThroughBooking(t, peer, issue.ID, "helper")
	assertSharedBridgeRoster(t, handler, map[string][]int64{"helper": {issue.ID}})
	for range 6 {
		p.f.offset.Add(int64(10 * time.Minute))
		if reply := peer.call(t, "ping", nil); reply["error"] != nil {
			t.Fatalf("ping failed: %s", reply["error"])
		}
	}
	assertSharedBridgeRoster(t, handler, map[string][]int64{"coordinator": nil})
	peer.close(t)
}

func claimThroughReceive(t *testing.T, p *peopleFixture, issue int64) {
	t.Helper()
	actor := bookingCaller().Actor
	actor.Scope = []string{"origin", ":push"}
	ref := fmt.Sprintf("refs/heads/fix/%d-work", issue)
	received := model.CIRequest{ReceiveID: fmt.Sprintf("parked-push-%d", issue), Repo: repository, Ref: ref, Actor: actor, ObjectSHA: head, Trigger: model.TriggerBranch}
	batch := stateport.BatchAcceptance{ReceiveID: received.ReceiveID, Repository: repository, Actor: actor, ClaimAgent: "push-helper", Received: []model.CIRequest{received}}
	if _, err := p.state.AcceptBatch(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	lines, err := p.state.ReceiveClaims(t.Context(), batch.ReceiveID)
	if err != nil || !reflect.DeepEqual(lines, []string{fmt.Sprintf("#%d claimed for 60m", issue)}) {
		t.Fatalf("parked push failed to claim: %v (%v)", lines, err)
	}
}

func assertSharedBridgeMCP(t *testing.T, peer *bookingBridge) {
	t.Helper()
	reply := peer.call(t, "tools/call", map[string]any{"name": "issue_list", "arguments": apicontract.IssueListArgs{Workspace: true}})
	var result struct{ StructuredContent apicontract.IssuePage }
	if err := json.Unmarshal(reply["result"], &result); err != nil || result.StructuredContent.Agents == nil {
		t.Fatalf("issue_list failed: %s (%v)", reply["error"], err)
	}
	if agents := result.StructuredContent.Agents; agents.Count != 3 || !reflect.DeepEqual(agents.ByVendor, map[string]int{"claude": 2, "other": 1}) || len(agents.Rows) != 0 {
		t.Errorf("MCP roster summary %+v, want two Claude agents, the pushing agent and compact output", agents)
	}
	if got := result.StructuredContent.Counts.Views["in-progress"]; got != 5 {
		t.Errorf("In-progress count %d, want five claims", got)
	}
}

func claimThroughBooking(t *testing.T, peer *bookingBridge, id int64, label string) {
	t.Helper()
	reply := peer.call(t, "tools/call", map[string]any{
		"name": "issue_lock", "arguments": apicontract.IssueLockArgs{ID: id, Agent: label, Host: "node", Vendor: "claude"},
	})
	var result struct {
		StructuredContent model.IssueLock
		IsError           bool
	}
	if err := json.Unmarshal(reply["result"], &result); err != nil || result.IsError || result.StructuredContent.Agent != label {
		t.Fatalf("issue_lock failed for %s: %s %s (%v)", label, reply["result"], reply["error"], err)
	}
}

func assertSharedBridgeRoster(t *testing.T, handler http.Handler, want map[string][]int64) {
	t.Helper()
	page := issueBookingWire(t, handler, "/api/issues?workspace=true&view=in-progress&limit=1")
	got := map[string][]int64{}
	for _, row := range page.Agents.Rows {
		if row.State == "connected" && row.Vendor != "claude" {
			t.Fatalf("wrong vendor: %+v", row)
		}
		got[row.Agent] = row.Issues
	}
	if !reflect.DeepEqual(got, want) || len(page.Agents.Rows) != len(want) || page.Agents.Count != len(want) {
		t.Fatalf("HTTP roster %v, count %d, by_vendor %v, want %v", got, page.Agents.Count, page.Agents.ByVendor, want)
	}
}
