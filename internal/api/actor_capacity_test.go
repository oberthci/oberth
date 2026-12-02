package api_test

import (
	"context"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/runtimeconfig"
)

func TestAgentsHoldWaitAndStreamAtConfiguredCapacity(t *testing.T) {
	for _, n := range []int{4, 30, 100} {
		t.Run(fmt.Sprint(n), func(t *testing.T) { checkAgentConnections(t, n) })
	}
}

func checkAgentConnections(t *testing.T, n int) {
	t.Helper()
	f, waiting, opened := heldConnectionFixture(t, n)
	// Four identities take 60 shared connections each; the fifth takes 16.
	for i := range 5 {
		c := admin()
		c.Actor.Identity = fmt.Sprintf("hog-%d", i)
		c.CredentialID = c.Actor.Identity
		f.auth.Set(c, nil)
		count := 64
		if i == 4 {
			count = 20
		}
		for range count {
			holdCapacityConnection(t, f, "wait", waiting)
			holdCapacityConnection(t, f, "native", opened)
		}
	}
	c := admin()
	c.Actor.Identity = "extra-agent"
	f.auth.Set(c, nil)
	for range 4 {
		holdCapacityConnection(t, f, "wait", waiting)
		holdCapacityConnection(t, f, "native", opened)
	}
	for _, tc := range []struct{ path, method, body, reason string }{
		{"/api/events/wait", "POST", "{}", "Server wait limit reached."},
		{"/api/runs/12345678/containerlog/stream?node_id=node&container=main", "GET", "", "Server log stream limit reached."},
	} {
		over := startSSE(f, tc.path, tc.method, tc.body)
		t.Cleanup(func() { over.cancel(); <-over.joined })
		select {
		case <-over.joined:
			if !strings.Contains(over.writer.Body.String(), tc.reason) {
				t.Fatal("wrong shared refusal", over.writer.Body.String())
			}
		case <-waiting:
			t.Fatal("fifth wait reached its handler with full pool")
		case <-opened:
			t.Fatal("fifth stream reached its source with full pool")
		}
	}
}

func heldConnectionFixture(t *testing.T, n int) (*fixture, chan struct{}, chan struct{}) {
	t.Helper()
	waiting, opened := make(chan struct{}, 64+n+1), make(chan struct{}, 64+n+1)
	closed := make(chan struct{}, 512+4*n)
	f := setup(t, func(c *api.Config, b *apicontract.Bindings) {
		c.Capacity = &runtimeconfig.Capacity{ConcurrentRuns: n}
		b.EventsWait.Handler = &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{Run: func(ctx context.Context) (apicontract.EventResult, error) {
			waiting <- struct{}{}
			<-ctx.Done()
			return apicontract.EventResult{}, ctx.Err()
		}}
		c.Streams = &fake.Streams{Open: func(context.Context, apicontract.Caller, apicontract.ContainerArgs) (io.ReadCloser, error) {
			reader, writer := io.Pipe()
			opened <- struct{}{}
			return &closeReader{ReadCloser: reader, writer: writer, closed: closed}, nil
		}}
	})
	return f, waiting, opened
}

func TestSharedIdentityKeepsMultipleTabsAndStreams(t *testing.T) {
	f, waiting, opened := heldConnectionFixture(t, 4)
	for range 2 {
		holdCapacityConnection(t, f, "wait", waiting)
	}
	for range 8 {
		holdCapacityConnection(t, f, "native", opened)
	}
}

func holdCapacityConnection(t *testing.T, f *fixture, kind string, ready chan struct{}) {
	t.Helper()
	method, path, body := "GET", "/api/runs/12345678/containerlog/stream?node_id=node&container=main", ""
	if kind == "wait" {
		method, path, body = "POST", "/api/events/wait", "{}"
	}
	p := startSSE(f, path, method, body)
	t.Cleanup(func() { p.cancel(); <-p.joined })
	select {
	case <-ready:
	case <-p.joined:
		t.Fatal("shared identity lost a live connection", kind, p.writer.Body.String())
	}
}

func TestMCPDiscoveryHasNoSessionBudget(t *testing.T) {
	f := setup(t, nil)
	for range 101 {
		w := discover(f)
		assertSuccess(t, w)
		if w.Header().Get("Mcp-Session-Id") != "" {
			t.Fatal("discovery allocated a session")
		}
	}
	// Caller-controlled session headers cannot increase the authenticated identity's share.
	f, started, _ := heldConnectionFixture(t, 4)
	for range 64 {
		holdCapacityConnection(t, f, "wait", started)
	}
	r := httptest.NewRequest("POST", "/api/events/wait", strings.NewReader("{}"))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer valid")
	r.Header.Set("Mcp-Session-Id", "forged-session")
	w := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, modernRequest(r))
	if !strings.Contains(w.Body.String(), "Identity wait limit reached.") {
		t.Fatal("session header bypassed identity share", w.Body.String())
	}
}
