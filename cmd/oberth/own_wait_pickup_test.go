package main

import (
	"strings"
	"testing"
)

func TestReviewOwnWaitDefaultRendersPickup(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		name := "omitted"
		if explicit {
			name = "explicit held"
		}
		t.Run(name, func(t *testing.T) {
			f, _ := productionHoldChain(t, false, "inline")
			f.listAndWait(t, 1)
			args := []string{"run", "wait", f.status.run.ID}
			if explicit {
				args = append(args, "--until", "held")
			}
			out := string(f.run(t, 0, args...))
			if !strings.Contains(out, "Held ") || !strings.Contains(out, "open_by") || !strings.Contains(out, "seconds_after_open") {
				t.Fatalf("own held wait omitted the pickup notice:\n%s", out)
			}
			checkNoticeCLIFields(t, out)
		})
	}
}

func TestOwnWaitBridgeRendersPickup(t *testing.T) {
	for _, until := range []string{"", "held"} {
		t.Run("until="+until, func(t *testing.T) {
			f, _ := productionHoldChain(t, false, "inline")
			f.listAndWait(t, 1)
			a, diagnostic := boundMCPApplication(t, f.status.svc.Bindings())
			encoder, decoder := mcpPeer(t, a, []string{"mcp", "--profile", "pinned"})
			request := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "run_wait", "arguments": map[string]any{"id": f.status.run.ID, "until": until}}}
			var reply struct {
				Result struct{ Content []struct{ Text string } }
				Error  any
			}
			if encoder.Encode(modernMCPFrame(request)) != nil || decoder.Decode(&reply) != nil || reply.Error != nil || len(reply.Result.Content) != 2 {
				t.Fatal("bridge wait failed", reply, diagnostic.String())
			}
			out := reply.Result.Content[1].Text
			if !strings.Contains(out, "Held ") {
				t.Fatal("bridge omitted pickup", out)
			}
			checkNoticeCLIFields(t, out)
		})
	}
}
