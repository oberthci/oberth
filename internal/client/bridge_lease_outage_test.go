package client

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

// bookingPeer sends one run_wait for each agent. The server accepts every request
// and answers none before it is back.
func bookingPeer(t *testing.T, agents []string, back time.Duration) (*bridgePeer, *atomic.Int32, func() time.Duration) {
	t.Helper()
	now := time.Now //nolint:forbidigo // synctest supplies this clock.
	start := now()
	since := func() time.Duration { return now().Sub(start) }
	bookings := &atomic.Int32{}
	cfg := bridgeProfile(t, nil)
	cfg.Config.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		root := r.Header.Get(apicontract.AgentLeaseHeader) == apicontract.AgentLeaseRegister
		if root {
			bookings.Add(1)
		}
		select {
		case <-time.After(back - since()):
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
		resp := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{}`)), Request: r}
		if root || r.Header.Get("Mcp-Method") == "server/discover" {
			fake.BridgeLeaseHeaders(resp.Header)
		}
		return resp, nil
	})
	cfg.Config.Now, cfg.Config.Wait = now, nil
	p := newBridgePeer(t, cfg)
	for _, agent := range agents {
		params := hostMeta()
		params["name"], params["arguments"] = "run_wait", map[string]any{"id": "run1", "timeout_s": 600}
		params["_meta"].(map[string]any)[apicontract.ClientAgentMeta] = agent
		p.hostSend(agent, "tools/call", params)
	}
	synctest.Wait()
	return p, bookings, since
}

// Every call ends with its own window, not after all earlier ones.
func TestBridgeBookingsEndWithinOneWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		agents := []string{"a", "b", "c", "d"}
		p, bookings, since := bookingPeer(t, agents, time.Hour)
		if got := bookings.Load(); got != 1 {
			t.Fatalf("%d bookings for one lease", got)
		}
		for range agents {
			data := <-p.frames
			if since() != reconnectWindow || !bytes.Contains(data, []byte(`"error"`)) {
				t.Errorf("after %s: %s", since(), data)
			}
		}
	})
}

// A cancelled call leaves at once. When it was the one that booked, another
// waiting call books instead of failing with it.
func TestBridgeCancelledBookingLeavesTheOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		agents := []string{"a", "b", "c"}
		p, bookings, since := bookingPeer(t, agents, 20*time.Second)
		for i := range agents[1:] {
			id := agents[i]
			p.hostSend(nil, "notifications/cancelled", map[string]any{"requestId": id})
			synctest.Wait()
			// The ID is free only when its request ended.
			p.listen(id, map[string]any{})
			p.wantFrame("cancelled call", streamAck(`"`+id+`"`, `{}`))
			p.wantFrame("end", streamEnd(`"`+id+`"`))
		}
		if since() != 0 {
			t.Fatal("a cancelled call waited", since())
		}
		var reply struct{ ID string }
		if data := <-p.frames; json.Unmarshal(data, &reply) != nil || reply.ID != "c" || since() != 20*time.Second {
			t.Fatalf("after %s: %s", since(), data)
		}
		if got := bookings.Load(); got < 1 || got > 3 {
			t.Fatal("bookings", got)
		}
	})
}
