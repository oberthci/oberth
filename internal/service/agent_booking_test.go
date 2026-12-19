package service_test

import (
	"bufio"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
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

func bookingCaller() apicontract.Caller {
	c := workerCaller()
	c.Actor.Kind = "agent"
	c.CredentialID = "booking-credential"
	return c
}

func agentBookingAPI(t *testing.T) (*peopleFixture, http.Handler, *apifake.Authenticator) {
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
	return p, s.Handler(), auth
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
	in   *io.PipeWriter
	out  *bufio.Scanner
	done chan error
}

func startBookingBridge(t *testing.T, handler http.Handler, vendor string, dropEnd bool) bookingBridge {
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
	peer := bookingBridge{in: write, out: bufio.NewScanner(read), done: make(chan error, 1)}
	cfg := client.BridgeConfig{Base: base, Profile: "agent", Config: client.Config{Transport: bookingTransport{handler, dropEnd}, Now: apifake.NewClock().Now}}
	go func() {
		err := client.Bridge(t.Context(), in, out, cfg)
		_ = in.CloseWithError(err)
		_ = out.CloseWithError(err)
		peer.done <- err
		close(peer.done)
	}()
	t.Cleanup(func() { _ = write.Close(); _ = read.Close(); <-peer.done })
	frame := peer.call(t, "initialize", map[string]any{"protocolVersion": "2025-11-25", "clientInfo": map[string]string{"name": vendor, "version": "1"}})
	if frame["result"] == nil || frame["error"] != nil {
		t.Fatalf("bridge initialization failed: %s", frame["error"])
	}
	return peer
}

func (p bookingBridge) call(t *testing.T, method string, params any) map[string]json.RawMessage {
	t.Helper()
	frameIn := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method}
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

func (p bookingBridge) close(t *testing.T) {
	t.Helper()
	if err := p.in.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-p.done; err != nil {
		t.Fatal(err)
	}
}
