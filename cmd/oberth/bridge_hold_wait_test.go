package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestBridgeWaitUsesServerSnapshot(t *testing.T) {
	for scenario, want := range map[string]string{"held": "Held build:", "patch-only": "patch only; no exec", "refused": "Secret step follows.", "timed-out": apicontract.WaitTimeoutGuidance, "ended": "next: oberth log"} {
		t.Run(scenario, func(t *testing.T) {
			b := fake.Bindings()
			result := bridgeWaitResult(scenario)
			b.RunWait.Handler = &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Value: result}
			lists := &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{}
			b.RunHoldList.Handler = lists
			a, diagnostic := boundMCPApplication(t, b)
			encoder, decoder := mcpPeer(t, a, []string{"mcp", "--profile", "pinned"})
			request := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "run_wait", "arguments": map[string]any{"id": result.Run.ID, "until": "held"}}}
			var reply struct {
				Result struct{ Content []struct{ Text string } }
			}
			if encoder.Encode(modernMCPFrame(request)) != nil || decoder.Decode(&reply) != nil || len(reply.Result.Content) < 2 {
				t.Fatal("bridge wait failed", reply, diagnostic.String())
			}
			var raw apicontract.WaitResult
			if json.Unmarshal([]byte(reply.Result.Content[0].Text), &raw) != nil || !reflect.DeepEqual(raw, result) {
				t.Fatal("bridge changed the server facts", raw)
			}
			out := reply.Result.Content[len(reply.Result.Content)-1].Text
			_, _, calls := lists.Observed()
			if !strings.Contains(out, nextStepText(result.Run.Next)) || !strings.Contains(out, want) || calls != 0 {
				t.Fatal("bridge display did not use the wait answer", calls, out)
			}
		})
	}
}

func bridgeWaitResult(scenario string) apicontract.WaitResult {
	notice := model.HeldNotice{RunID: "deadbeef", Step: "build", NodeID: "node", PodUID: "pod", Generation: 1, Actionable: true, Guidance: "Inspect the failed step."}
	result := apicontract.WaitResult{Run: &stepmodel.RunSummary{ID: notice.RunID, Status: stepmodel.RunRunning, Next: stepmodel.NextCall("run_logs", map[string]any{"id": "deadbeef", "step": "build"})}}
	switch scenario {
	case "patch-only":
		notice.PatchOnly = true
	case "refused":
		notice.Actionable, notice.Reason = false, "Secret step follows."
	case "timed-out":
		result.TimedOut = true
	case "ended":
		result.HoldEnds = []model.HoldEnd{{HeldNotice: notice, Outcome: "released"}}
	}
	if scenario != "ended" {
		result.HeldNotices = []model.HeldNotice{notice}
	}
	return result
}
