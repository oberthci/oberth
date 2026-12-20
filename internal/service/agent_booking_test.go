package service_test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestStdioAgentLeaseRegistrationAndRoster(t *testing.T) {
	p, handler, auth := agentBookingAPI(t)
	issue := createTask(t, p, "origin", "visible task")
	other := createTask(t, p, "origin", "other task")
	t.Setenv("OBERTH_AGENT", "worker-one")
	t.Setenv("OBERTH_ISSUE", strconv.FormatInt(issue.ID, 10))
	first := startBookingBridge(t, handler, "anthropic", false)
	t.Setenv("OBERTH_ISSUE", "-1")
	second := startBookingBridge(t, handler, "openai", false)
	assertBookedRows(t, handler, issue, other)
	assertBookingScope(t, p, handler, auth)
	first.close(t)
	if got := issueBookingWire(t, handler, "/api/issues?workspace=true"); got.Agents.Count != 1 || got.Agents.ByVendor["chatgpt"] != 1 {
		t.Fatalf("bridge exit did not deregister: %+v", got.Agents)
	}
	second.close(t)
}

func TestStdioAgentLeaseSharedBridgeRoster(t *testing.T) {
	p, server, auth := agentBookingServer(t)
	handler := server.Handler()
	reader := bookingCaller()
	reader.Actor.Scope = []string{"origin", "mirror"}
	p.f.store.Actors[reader.Actor.Fingerprint] = reader.Actor
	auth.Set(reader, nil)
	first := createTask(t, p, "origin", "first claim")
	second := createTask(t, p, "origin", "second claim")
	third := createTask(t, p, "origin", "another claim for the second helper")
	t.Setenv("OBERTH_AGENT", "helper-a")
	t.Setenv("OBERTH_ISSUE", strconv.FormatInt(first.ID, 10))
	peer := startBookingBridge(t, handler, "anthropic", true)
	assertSharedBridgeRoster(t, handler, map[string][]int64{"helper-a": {first.ID}})
	claimThroughBooking(t, peer, first.ID, "helper-a")
	claimThroughBooking(t, peer, second.ID, "helper-b")
	claimThroughBooking(t, peer, third.ID, "helper-b")
	unbooked := createTask(t, p, "origin", "unbooked claim")
	other := &leaseMCP{t: t, p: p, server: server}
	other.call("issue_lock", apicontract.IssueLockArgs{ID: unbooked.ID, Agent: "helper-b", Vendor: "claude"})
	claimThroughReceive(t, p, createTask(t, p, "origin", "parked push").ID)
	assertSharedBridgeMCP(t, peer)
	want := map[string][]int64{"helper-a": {first.ID}, "helper-b": {third.ID, second.ID}}
	assertSharedBridgeRoster(t, handler, want)
	page := issueBookingWire(t, handler, "/api/issues?workspace=true&upstreams=mirror")
	if page.Agents.Count != 1 || page.Agents.ByVendor["claude"] != 1 || len(page.Agents.Rows) != 1 ||
		page.Agents.Rows[0].Agent != "helper-a" || len(page.Agents.Rows[0].Issues) != 0 {
		t.Fatalf("scoped reader should see the booking without origin claims: %+v", page.Agents)
	}
	peer.close(t)
	assertSharedBridgeRoster(t, handler, want)
	p.f.offset.Add(int64(stateport.AgentLeaseTTL))
	assertSharedBridgeRoster(t, handler, map[string][]int64{})
}

func TestStdioAgentLeaseHelperExpiresWithClaim(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	issue := createTask(t, p, "origin", "expiring claim")
	t.Setenv("OBERTH_AGENT", "coordinator")
	t.Setenv("OBERTH_ISSUE", "")
	peer := startBookingBridge(t, handler, "anthropic", false)
	claimThroughBooking(t, peer, issue.ID, "helper")
	assertSharedBridgeRoster(t, handler, map[string][]int64{"coordinator": nil, "helper": {issue.ID}})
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
	received := model.CIRequest{ReceiveID: "parked-push", Repo: repository, Ref: ref, Actor: actor, ObjectSHA: head, Trigger: model.TriggerBranch}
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
	if agents := result.StructuredContent.Agents; agents.Count != 2 || !reflect.DeepEqual(agents.ByVendor, map[string]int{"claude": 2}) || len(agents.Rows) != 0 {
		t.Errorf("MCP roster summary %+v, want two Claude agents and compact output", agents)
	}
	if got := result.StructuredContent.Counts.Working; got != 5 {
		t.Errorf("Working count %d, want five claims", got)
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
	page := issueBookingWire(t, handler, "/api/issues?workspace=true&view=working&limit=1")
	got := map[string][]int64{}
	for _, row := range page.Agents.Rows {
		if row.State != "connected" || row.Vendor != "claude" {
			t.Fatalf("wrong connection or vendor: %+v", row)
		}
		got[row.Agent] = row.Issues
	}
	if !reflect.DeepEqual(got, want) || len(page.Agents.Rows) != len(want) || page.Agents.Count != len(want) || page.Agents.ByVendor["claude"] != len(want) {
		t.Fatalf("HTTP roster %v, count %d, by_vendor %v, want %v", got, page.Agents.Count, page.Agents.ByVendor, want)
	}
}

func TestStdioAgentLeaseBookingLabel(t *testing.T) {
	for _, tc := range []struct {
		name, label, want string
	}{
		{"explicit", "A._-" + strings.Repeat("9", 20), "A._-" + strings.Repeat("9", 20)},
		{"default", "", "worker"},
		{"leading underscore", "_lane", ""},
		{"overlength", strings.Repeat("a", 25), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, handler, _ := agentBookingAPI(t)
			t.Setenv("OBERTH_AGENT", tc.label)
			t.Setenv("OBERTH_ISSUE", "")
			peer := openBookingBridge(t, handler, false)
			var want []string
			if tc.want == "" {
				assertBookingLabelRefusal(t, peer.initialize(t, "anthropic"))
			} else {
				peer.requireInitialized(t, "anthropic")
				want = []string{tc.want}
			}
			rows, err := p.state.LiveAgentLeases(t.Context(), p.f.c.Now())
			if err != nil {
				t.Fatal(err)
			}
			var labels []string
			for _, row := range rows {
				labels = append(labels, row.Label.Agent)
			}
			if !reflect.DeepEqual(labels, want) {
				t.Fatalf("stored labels %q, want %q", labels, want)
			}
			peer.close(t)
		})
	}
}

func assertBookingLabelRefusal(t *testing.T, reply map[string]json.RawMessage) {
	t.Helper()
	var problem struct {
		Code int
		Data struct {
			Code   publicerr.Code
			Remedy string
		}
	}
	if err := json.Unmarshal(reply["error"], &problem); err != nil || problem.Code != -32602 ||
		problem.Data.Code != publicerr.InvalidInput || !strings.Contains(problem.Data.Remedy, "OBERTH_AGENT") || reply["result"] != nil {
		t.Fatalf("invalid booking label must get an input error, got result %s and error %s", reply["result"], reply["error"])
	}
}

func assertBookedRows(t *testing.T, handler http.Handler, issue, other model.Issue) {
	t.Helper()
	page := issueBookingWire(t, handler, "/api/issues?workspace=true&limit=1&view=working")
	if page.Agents.Count != 2 || len(page.Agents.Rows) != 2 || !reflect.DeepEqual(page.Agents.ByVendor, map[string]int{"claude": 1, "chatgpt": 1}) || len(page.Issues) != 0 {
		t.Fatalf("expected two bookings under one label and uplink, with no claims: %+v", page)
	}
	for _, v := range page.Agents.Rows {
		assertBookedRow(t, v, issue.ID)
	}
	for _, v := range []struct {
		id   int64
		want int
	}{{issue.ID, 1}, {other.ID, 0}} {
		read := issueBookingDetail(t, handler, v.id)
		if read.Agents == nil || read.Agents.Count != v.want || read.Lock != nil {
			t.Fatalf("issue %d booking count: %+v", v.id, read.Agents)
		}
	}
}

func assertBookedRow(t *testing.T, v model.OnlineAgent, issue int64) {
	t.Helper()
	if v.Agent != "worker-one" || v.State != "connected" || v.StartedAt.IsZero() {
		t.Fatal("missing bridge facts", v)
	}
	if v.Vendor == "claude" && !reflect.DeepEqual(v.Issues, []int64{issue}) || v.Vendor == "chatgpt" && len(v.Issues) != 0 {
		t.Fatal("wrong issue association", v)
	}
}

func assertBookingScope(t *testing.T, p *peopleFixture, handler http.Handler, auth *apifake.Authenticator) {
	t.Helper()
	caller := bookingCaller()
	caller.Actor.Scope = []string{"mirror"}
	p.f.store.Actors[caller.Actor.Fingerprint] = caller.Actor
	auth.Set(caller, nil)
	if got := issueBookingWire(t, handler, "/api/issues?workspace=true"); got.Agents.Count != 0 {
		t.Fatal("foreign upstream saw a booking", got.Agents)
	}
	original := bookingCaller()
	p.f.store.Actors[original.Actor.Fingerprint] = original.Actor
	auth.Set(original, nil)
}

func TestStdioAgentLeaseRenewalAndCrashExpiry(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	t.Setenv("OBERTH_AGENT", "worker-one")
	t.Setenv("OBERTH_ISSUE", "")
	peer := startBookingBridge(t, handler, "anthropic", true)
	start := p.f.c.Now()
	if rows, err := p.state.LiveAgentLeases(t.Context(), start); err != nil || len(rows) != 1 {
		t.Fatalf("registration was not committed to SQLite: %d %v", len(rows), err)
	}
	p.f.offset.Add(int64(14 * time.Minute))
	peer.call(t, "ping", nil)
	p.f.offset.Add(int64(14 * time.Minute))
	peer.call(t, "unknown/method", nil)
	if reply := peer.call(t, "ping", map[string]bool{"unexpected": true}); reply["error"] == nil {
		t.Fatal("malformed ping was accepted")
	}
	peer.close(t) // The transport drops the end notification, as after a process crash.
	page := issueBookingWire(t, handler, "/api/issues?workspace=true")
	if len(page.Agents.Rows) != 1 || page.Agents.Rows[0].LastAction.Operation != "ping" || !page.Agents.Rows[0].LastAction.At.Equal(start.Add(14*time.Minute)) {
		t.Fatalf("valid call must renew and keep last action until expiry: %+v", page.Agents)
	}
	p.f.offset.Add(int64(time.Minute))
	if got := issueBookingWire(t, handler, "/api/issues?workspace=true"); got.Agents.Count != 0 || len(got.Agents.ByVendor) != 0 || len(got.Agents.Rows) != 0 {
		t.Fatalf("crashed bridge counted at deadline: %+v", got.Agents)
	}
}

func TestStdioAgentLeaseWildcardGrant(t *testing.T) {
	p, handler, auth := agentBookingAPI(t)
	issue := createTask(t, p, "origin", "visible task")
	caller := bookingCaller()
	scope, err := apicontract.ExplicitUplinkScope([]string{"*"})
	if err != nil {
		t.Fatal(err)
	}
	caller.Actor.Scope = scope
	p.f.store.Actors[caller.Actor.Fingerprint] = caller.Actor
	auth.Set(caller, nil)
	t.Setenv("OBERTH_AGENT", "wildcard-worker")
	t.Setenv("OBERTH_ISSUE", strconv.FormatInt(issue.ID, 10))
	peer := startBookingBridge(t, handler, "anthropic", false)
	for _, action := range []string{"server/discover", "ping"} {
		page := issueBookingWire(t, handler, "/api/issues?workspace=true")
		if len(page.Agents.Rows) != 1 || !reflect.DeepEqual(page.Agents.Rows[0].Issues, []int64{issue.ID}) || page.Agents.Rows[0].LastAction.Operation != action {
			t.Fatalf("wildcard booking after %s: %+v", action, page.Agents)
		}
		if got := issueBookingWire(t, handler, "/api/issues?workspace=true&upstreams="); got.Agents.Count != 0 {
			t.Fatal("empty reader selection exposed a booking", got.Agents)
		}
		if action == "server/discover" {
			p.f.offset.Add(int64(time.Minute))
			peer.call(t, "ping", nil)
		}
	}
	peer.close(t)
}

func TestStdioAgentLeaseIssueRows(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	issue := createTask(t, p, "origin", "shared task")
	leaseClaim(t, p, bookingCaller(), apicontract.IssueLockArgs{ID: issue.ID, Agent: "holder", Host: "node"})
	t.Setenv("OBERTH_ISSUE", strconv.FormatInt(issue.ID, 10))
	t.Setenv("OBERTH_AGENT", "worker-a")
	first := startBookingBridge(t, handler, "anthropic", false)
	t.Setenv("OBERTH_AGENT", "worker-b")
	second := startBookingBridge(t, handler, "anthropic", true)
	assertIssueBookingLabels(t, handler, issue.ID, []string{"worker-a", "worker-b"})
	t.Setenv("OBERTH_AGENT", "worker-a")
	assertCompactIssueBookings(t, first, issue.ID)
	first.close(t)
	assertIssueBookingLabels(t, handler, issue.ID, []string{"worker-b"})
	second.close(t)
	p.f.offset.Add(int64(stateport.AgentLeaseTTL))
	assertIssueBookingLabels(t, handler, issue.ID, nil)
}

func assertCompactIssueBookings(t *testing.T, peer *bookingBridge, id int64) {
	t.Helper()
	for _, observer := range []bool{false, true} {
		reply := peer.call(t, "tools/call", map[string]any{
			"name": "issue_get", "arguments": map[string]int64{"id": id},
			"_meta": map[string]bool{apicontract.ObserverMeta: observer},
		})
		var tool struct{ StructuredContent model.Issue }
		if err := json.Unmarshal(reply["result"], &tool); err != nil || tool.StructuredContent.Agents == nil ||
			tool.StructuredContent.Agents.Count != 2 || len(tool.StructuredContent.Agents.Rows) != 0 {
			t.Fatalf("issue_get must carry a compact booking summary with observer=%t: result=%s error=%s (%v)", observer, reply["result"], reply["error"], err)
		}
		reply = peer.call(t, "tools/call", map[string]any{
			"name": "issue_list", "arguments": map[string]bool{"workspace": true},
			"_meta": map[string]bool{apicontract.ObserverMeta: observer},
		})
		var list struct{ StructuredContent apicontract.IssuePage }
		if err := json.Unmarshal(reply["result"], &list); err != nil || list.StructuredContent.Agents == nil ||
			list.StructuredContent.Agents.Count != 2 || len(list.StructuredContent.Agents.Rows) != 0 {
			t.Fatalf("issue_list must carry a compact booking summary with observer=%t: result=%s error=%s (%v)", observer, reply["result"], reply["error"], err)
		}
	}
}

func assertIssueBookingLabels(t *testing.T, handler http.Handler, id int64, want []string) {
	t.Helper()
	var issue model.Issue
	bookingRead(t, handler, "/api/issues/"+strconv.FormatInt(id, 10)+"?activity=all", &issue)
	if issue.Lock == nil || issue.Lock.Agent != "holder" || issue.Agents == nil || issue.Agents.Count != len(want) || issue.Agents.ByVendor["claude"] != len(want) {
		t.Fatalf("claim holder or booking summary: lock=%+v agents=%+v", issue.Lock, issue.Agents)
	}
	var labels []string
	for _, row := range issue.Agents.Rows {
		labels = append(labels, row.Agent)
	}
	if !reflect.DeepEqual(labels, want) {
		t.Fatalf("issue booking labels %v, want %v", labels, want)
	}
}

func TestIssueBookingRowsKeepCompleteBodyReadableAtCapacity(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	body := strings.Repeat("x", model.IssueBytes-4096)
	issue := createTask(t, p, "origin", body)
	now := p.f.c.Now()
	booking := stateport.AgentLease{
		Label: model.IssueSession{Agent: strings.Repeat("a", 24), Host: strings.Repeat("h", 40)},
		Issue: issue.ID, Vendor: "claude", Started: now, Scope: []string{"origin"},
		Action: model.AgentAction{Operation: "server/discover", At: now},
	}
	for i := range stateport.IssueSessionLimit + 1 {
		booking.Label.Owner = fmt.Sprintf("uplink-%d", i/64)
		got, err := p.state.BookAgentLease(t.Context(), strconv.Itoa(i), booking)
		if err != nil || got != (i < stateport.IssueSessionLimit) {
			t.Fatalf("global booking limit at %d: accepted=%t %v", i, got, err)
		}
	}
	read := issueBookingDetail(t, handler, issue.ID)
	if read.Body != body || read.Agents == nil || len(read.Agents.Rows) != stateport.IssueSessionLimit {
		t.Fatal("issue detail lost its body or linked bookings at capacity")
	}
}

func TestStdioAgentLeaseCapacityRefusesAndRebooks(t *testing.T) {
	_, handler, _ := agentBookingAPI(t)
	t.Setenv("OBERTH_AGENT", "worker-one")
	var peers []*bookingBridge
	for range 64 {
		peers = append(peers, startBookingBridge(t, handler, "anthropic", false))
	}
	peers[0].requireInitialized(t, "anthropic")
	t.Setenv("OBERTH_AGENT", "waiting-worker")
	waiting := openBookingBridge(t, handler, false)
	reply := waiting.initialize(t, "anthropic")
	var problem struct{ Message string }
	if err := json.Unmarshal(reply["error"], &problem); err != nil || problem.Message != "Agent booking capacity reached." || reply["result"] != nil {
		t.Fatalf("65th bridge must get a bounded refusal: %v %s", err, reply["error"])
	}
	if got := issueBookingWire(t, handler, "/api/issues?workspace=true"); got.Agents.Count != 64 {
		t.Fatal("stored booking count at capacity", got.Agents.Count)
	}
	peers[0].close(t)
	waiting.requireInitialized(t, "anthropic")
	page := issueBookingWire(t, handler, "/api/issues?workspace=true")
	if page.Agents.Count != 64 || page.Agents.Rows[0].Agent != "waiting-worker" {
		t.Fatal("rediscovery did not fill the freed slot", page.Agents)
	}
}

func bookingCaller() apicontract.Caller {
	c := workerCaller()
	c.Actor.Kind = "agent"
	c.CredentialID = "booking-credential"
	return c
}

func agentBookingAPI(t *testing.T) (*peopleFixture, http.Handler, *apifake.Authenticator) {
	t.Helper()
	p, server, auth := agentBookingServer(t)
	return p, server.Handler(), auth
}

func agentBookingServer(t *testing.T) (*peopleFixture, *api.Server, *apifake.Authenticator) {
	t.Helper()
	p := issueUpstreamPeople(t, true)
	registerIssueUpstream(t, p, "mirror")
	registry, err := api.Builtin(p.f.s.Bindings())
	if err != nil {
		t.Fatal(err)
	}
	auth := apifake.NewAuth(bookingCaller())
	runtime := apifake.NewClock().Runtime()
	runtime.Now = p.f.c.Now
	s, err := api.New(api.Config{AgentLeases: p.state, IssueSessions: p.state, Registry: registry, Views: p.f.s.Views(), Auth: auth, Runtime: runtime, Classify: publicerr.Classify, FailureLog: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.BeginDrain)
	return p, s, auth
}

func issueBookingWire(t *testing.T, handler http.Handler, path string) apicontract.IssuePage {
	t.Helper()
	var page apicontract.IssuePage
	bookingRead(t, handler, path, &page)
	if page.Agents == nil {
		t.Fatal("missing Agents summary")
	}
	return page
}

func issueBookingDetail(t *testing.T, handler http.Handler, id int64) model.Issue {
	t.Helper()
	var issue model.Issue
	bookingRead(t, handler, "/api/issues/"+strconv.FormatInt(id, 10), &issue)
	return issue
}

func bookingRead(t *testing.T, handler http.Handler, path string, out any) {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Header.Set("Authorization", "Bearer valid")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if err := json.Unmarshal(w.Body.Bytes(), out); w.Code != 200 || err != nil {
		t.Fatalf("read %s: %d %s %v", path, w.Code, w.Body.String(), err)
	}
}

type bookingTransport struct {
	http.Handler
	dropEnd bool
}

func (rt bookingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	w := httptest.NewRecorder()
	if rt.dropEnd && req.Header.Get("Mcp-Method") == apicontract.SessionEndMethod {
		w.WriteHeader(http.StatusAccepted)
	} else {
		rt.ServeHTTP(w, req)
	}
	return w.Result(), nil
}

type bookingBridge struct {
	in     *io.PipeWriter
	out    *bufio.Scanner
	done   chan error
	nextID int
}

func startBookingBridge(t *testing.T, handler http.Handler, vendor string, dropEnd bool) *bookingBridge {
	t.Helper()
	peer := openBookingBridge(t, handler, dropEnd)
	peer.requireInitialized(t, vendor)
	return peer
}

func openBookingBridge(t *testing.T, handler http.Handler, dropEnd bool) *bookingBridge {
	t.Helper()
	base := t.TempDir()
	dir := filepath.Join(base, "agent")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"installation.json": `{"server_url":"https://127.0.0.1","uplink":true}`, "token": "valid"} {
		if err := client.WritePrivate(filepath.Join(dir, name), []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	in, write := io.Pipe()
	read, out := io.Pipe()
	peer := &bookingBridge{in: write, out: bufio.NewScanner(read), done: make(chan error, 1)}
	cfg := client.BridgeConfig{Base: base, Profile: "agent", Config: client.Config{Transport: bookingTransport{handler, dropEnd}, Now: apifake.NewClock().Now}}
	go func() {
		err := client.Bridge(t.Context(), in, out, cfg)
		_ = in.CloseWithError(err)
		_ = out.CloseWithError(err)
		peer.done <- err
		close(peer.done)
	}()
	t.Cleanup(func() { _ = write.Close(); _ = read.Close(); <-peer.done })
	return peer
}

func (p *bookingBridge) initialize(t *testing.T, vendor string) map[string]json.RawMessage {
	t.Helper()
	return p.call(t, "initialize", map[string]any{"protocolVersion": "2025-11-25", "clientInfo": map[string]string{"name": vendor, "version": "1"}})
}

func (p *bookingBridge) requireInitialized(t *testing.T, vendor string) {
	t.Helper()
	frame := p.initialize(t, vendor)
	if frame["result"] == nil || frame["error"] != nil {
		t.Fatalf("bridge initialization failed: %s", frame["error"])
	}
}

func (p *bookingBridge) call(t *testing.T, method string, params any) map[string]json.RawMessage {
	t.Helper()
	p.nextID++
	frameIn := map[string]any{"jsonrpc": "2.0", "id": p.nextID, "method": method}
	if params != nil {
		frameIn["params"] = params
	}
	if err := json.NewEncoder(p.in).Encode(frameIn); err != nil {
		t.Fatal(err)
	}
	var frame map[string]json.RawMessage
	if !p.out.Scan() || json.Unmarshal(p.out.Bytes(), &frame) != nil {
		t.Fatal("missing bridge reply", p.out.Err())
	}
	return frame
}

func (p *bookingBridge) close(t *testing.T) {
	t.Helper()
	if err := p.in.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-p.done; err != nil {
		t.Fatal(err)
	}
}
