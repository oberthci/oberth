package client

import (
	"bytes"
	"io"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestChannelReplyClaimsOnlyTheNotifiedHold(t *testing.T) {
	b := fake.Bindings()
	claims := &fake.Handler[apicontract.RunHoldClaimArgs, apicontract.RunHoldClaimResult]{}
	b.RunHoldClaim.Handler = claims
	cfg := bridgeProfile(t, streamingTransport(server(t, b)))
	cfg.Channel = true
	p := newBridgePeer(t, cfg)
	p.send(1, "initialize", map[string]any{"protocolVersion": "2025-11-25", "clientInfo": map[string]string{"name": "claude-code", "version": "fixture"}})
	checkChannelInitialization(t, p.frame(), 0)
	p.send(2, "tools/list", nil)
	if raw := p.frame(); !bytes.Contains(raw, []byte(`"name":"channel_reply"`)) {
		t.Fatal("missing reply tool", string(raw))
	}
	args := map[string]any{"id": "invented-run", "step": "build", "hold_generation": 1, "pod_uid": "pod-1", "note": "checking producer"}
	p.tool(3, "channel_reply", args, nil)
	if raw := p.frame(); !bytes.Contains(raw, []byte(`"isError":false`)) {
		t.Fatal(string(raw))
	}
	for i, bad := range []string{"agent", "planted", "argv", "expect_s", "patch"} {
		args[bad] = "bad"
		p.tool(4+i, "channel_reply", args, nil)
		if raw := p.frame(); !bytes.Contains(raw, []byte(`"code":-32602`)) {
			t.Fatal(bad, string(raw))
		}
		delete(args, bad)
	}
	inputs, _, _ := claims.Observed()
	if len(inputs) != 1 || inputs[0].PodUID == nil || *inputs[0].PodUID != "pod-1" || inputs[0].Note != "checking producer" || inputs[0].Step != "build" || inputs[0].HoldGeneration != 1 || inputs[0].ID != "invented-run" {
		t.Fatal(inputs)
	}
}

func TestChannelReplyDoesNotReplayOnLostResponse(t *testing.T) {
	var calls atomic.Int32
	h := server(t, fake.Bindings())
	cfg := bridgeProfile(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		if readBridgeRequest(r).Method == "tools/call" {
			calls.Add(1)
			return nil, io.EOF
		}
		return handlerTransport(h).RoundTrip(r)
	}))
	cfg.Channel = true
	p := newBridgePeer(t, cfg)
	p.send(1, "initialize", map[string]any{"protocolVersion": "2025-11-25", "clientInfo": map[string]string{"name": "claude-code", "version": "fixture"}})
	checkChannelInitialization(t, p.frame(), 0)
	p.tool(2, "channel_reply", map[string]any{"id": "run1", "step": "build", "hold_generation": 1, "pod_uid": "pod-1", "note": "inspecting"}, nil)
	if raw := p.frame(); calls.Load() != 1 || !bytes.Contains(raw, []byte("Reply lost; nothing was retried.")) {
		t.Fatalf("claim attempts %d, response %s", calls.Load(), raw)
	}
}
