package service_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
)

type footerWire struct {
	leases []string
	req    apicontract.MCPRequest
	status int
}

func TestFooterDoesNotRebookAnExpiredAgentLease(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	t.Setenv("OBERTH_AGENT", "root")
	done := make(chan footerWire, 1)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req apicontract.MCPRequest
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &req)
		r.Body = io.NopCloser(bytes.NewReader(body))
		reply := leaseRPCRecorder(w)
		handler.ServeHTTP(reply, r)
		if req.Method == "tools/call" {
			done <- footerWire{r.Header.Values(apicontract.AgentLeaseHeader), req, reply.status}
		}
	})
	peer := startBookingBridge(t, h, "openai", false)
	p.f.offset.Add(int64(16 * time.Minute))

	footer := readFooter(t, peer, done)
	if !bytes.Contains(footer, []byte("Oberth: idle, runs show after the next call")) {
		t.Fatalf("footer of an idle agent: %s", footer)
	}
	live, err := p.state.LiveAgentLeases(t.Context(), p.f.c.Now())
	if err != nil || len(live) != 0 {
		t.Fatal("footer booked a lease", len(live), err)
	}
	peer.close(t)
}

func readFooter(t *testing.T, peer *bookingBridge, done <-chan footerWire) []byte {
	t.Helper()
	read := map[string]any{"uri": "ui://oberth/runs"}
	leaseOK(t, peer.call(t, "resources/read", read))
	sent := <-done
	meta := sent.req.Metadata().Meta
	if sent.status != http.StatusUnauthorized || len(sent.leases) != 1 || meta[apicontract.LeaseSessionMeta] != nil || string(meta[apicontract.ClientAgentMeta]) != `""` || !sent.req.Observer() {
		t.Fatal("the expired observer must be refused without rebooking or renewing")
	}
	// The host reads a cached tree, so wait for the refresh to replace it.
	timeout, tick := time.After(30*time.Second), time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-timeout:
			t.Fatal("footer was not refreshed")
		case <-tick.C:
			if footer := peer.call(t, "resources/read", read)["result"]; !bytes.Contains(footer, []byte("reading runs")) {
				return footer
			}
		}
	}
}
