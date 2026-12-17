package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestBridgePreservesServerHoldRefusal(t *testing.T) {
	for _, until := range []string{"", "held"} {
		t.Run("until="+until, func(t *testing.T) {
			f, hold := mixedRefusalStatus(t)
			a, diagnostic := boundMCPApplication(t, f.svc.Bindings())
			encoder, decoder := mcpPeer(t, a, []string{"mcp", "--profile", "pinned"})
			request := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "run_wait", "arguments": map[string]any{"id": f.run.ID, "until": until, "timeout_s": 1}}}
			var reply struct {
				Result struct{ Content []struct{ Text string } }
				Error  any
			}
			if encoder.Encode(modernMCPFrame(request)) != nil || decoder.Decode(&reply) != nil || reply.Error != nil || len(reply.Result.Content) < 2 {
				t.Fatal("bridge wait failed", reply, diagnostic.String())
			}
			var facts apicontract.WaitResult
			if err := json.Unmarshal([]byte(reply.Result.Content[0].Text), &facts); err != nil || len(facts.HeldNotices) != 2 || len(facts.HoldRefusals) != 0 {
				t.Fatal("bridge changed the server facts", facts, err)
			}
			display := reply.Result.Content[len(reply.Result.Content)-1].Text
			if !strings.Contains(display, hold.Reason) || !strings.Contains(display, "Held other:") {
				t.Fatalf("server hold refusal or next action was discarded: %s", display)
			}
		})
	}
}
