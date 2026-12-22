package service_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/stateport"
)

// Exercise the real channel producer: the wire probe cannot catch lost host metadata.
func TestChannelProcessLeaseKeepsHostVendorAndSharesBridgeRow(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	before, err := p.state.Events(t.Context(), stateport.EventFilter{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBERTH_AGENT", "worker-one")
	t.Setenv("OBERTH_AGENT_SESSION", "shared-agent-instance")
	tools := startBookingBridge(t, handler, "anthropic", false)
	defer tools.close(t)
	reads := make(chan struct{})
	var firstRead sync.Once
	observed := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Mcp-Name") == "events_wait" {
			firstRead.Do(func() { close(reads) })
		}
		// Channel reads use SSE frames, including a write deadline on each frame.
		handler.ServeHTTP(channelWriteRecorder{w.(*httptest.ResponseRecorder)}, r)
	})
	channel := openBookingBridgeTransport(t, bookingTransport{observed, false}, func(cfg *client.BridgeConfig) { cfg.Channel = true })
	channel.requireInitialized(t, "anthropic")
	if err := json.NewEncoder(channel.in).Encode(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}); err != nil {
		t.Fatal(err)
	}
	<-reads // Initial discovery has committed the channel's own lease.
	original := channelProcessLease(t, p, 2)
	assertChannelRosterCount(t, handler, 1)
	// Repeated initialization cannot change the identity of this process.
	channel.requireInitialized(t, "openai")
	p.f.offset.Add(int64(14 * time.Minute))
	leaseOK(t, channel.call(t, "tools/call", map[string]any{"name": "channel_catch_up", "arguments": map[string]any{"event_id": 0}}))
	p.f.offset.Add(int64(2 * time.Minute))
	if renewed := channelProcessLease(t, p, 1); renewed.ID != original.ID {
		t.Fatal("channel replaced a live lease instead of renewing it")
	}
	assertChannelRosterCount(t, handler, 1)
	p.f.offset.Add(int64(16 * time.Minute))
	leaseOK(t, channel.call(t, "tools/call", map[string]any{"name": "channel_catch_up", "arguments": map[string]any{"event_id": 0}}))
	if rebooked := channelProcessLease(t, p, 1); rebooked.ID == original.ID {
		t.Fatal("channel reused an expired lease")
	}
	channel.close(t)
	assertChannelRosterCount(t, handler, 0)
	after, err := p.state.Events(t.Context(), stateport.EventFilter{Limit: 1})
	if err != nil || after.LatestID != before.LatestID {
		t.Fatalf("channel bookkeeping emitted events: latest %d -> %d, %v", before.LatestID, after.LatestID, err)
	}
}

func assertChannelRosterCount(t *testing.T, handler http.Handler, want int) {
	t.Helper()
	if page := issueBookingWire(t, handler, "/api/issues?workspace=true"); page.Agents.Count != want {
		t.Fatalf("agent count = %d, want %d", page.Agents.Count, want)
	}
}

func channelProcessLease(t *testing.T, p *peopleFixture, count int) stateport.AgentLeaseObservation {
	t.Helper()
	rows, err := p.state.LiveAgentLeases(t.Context(), p.f.c.Now())
	if err != nil || len(rows) != count {
		t.Fatalf("tools and channel leases: %d, want %d, %v", len(rows), count, err)
	}
	var channel stateport.AgentLeaseObservation
	for _, row := range rows {
		if row.Source == "channel" {
			channel = row
		}
	}
	if channel.ID == "" || channel.Vendor != "claude" {
		t.Fatalf("channel lost host identity: source %q, vendor %q", channel.Source, channel.Vendor)
	}
	return channel
}
