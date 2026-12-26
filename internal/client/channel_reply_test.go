package client

import (
	"bytes"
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
	if len(inputs) != 1 || inputs[0].PodUID != "pod-1" || inputs[0].Note != "checking producer" || inputs[0].Step != "build" || inputs[0].HoldGeneration != 1 || inputs[0].ID != "invented-run" {
		t.Fatal(inputs)
	}
}
