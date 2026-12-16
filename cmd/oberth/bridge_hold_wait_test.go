package main

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestBridgeWaitPickupUsesCurrentList(t *testing.T) {
	for _, scenario := range []string{"omitted", "held", "current-notice", "any", "finished", "terminal", "timed-out", "no-notices", "ended", "refused", "other-run", "read-refused"} {
		t.Run(scenario, func(t *testing.T) {
			b := fake.Bindings()
			result, hold, until := bridgeWaitScenario(scenario)
			lists := 0
			b.RunWait.Handler = &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Value: result}
			b.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Run: bridgePickupList(scenario, hold, &lists)}
			a, diagnostic := boundMCPApplication(t, b)
			encoder, decoder := mcpPeer(t, a, []string{"mcp", "--profile", "pinned"})
			request := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "run_wait", "arguments": map[string]any{"id": result.Run.ID, "until": until}}}
			var reply struct {
				Result struct{ Content []struct{ Text string } }
			}
			if encoder.Encode(modernMCPFrame(request)) != nil || decoder.Decode(&reply) != nil || len(reply.Result.Content) < 2 {
				t.Fatal("bridge wait failed", reply, diagnostic.String())
			}
			var raw apicontract.WaitResult
			if json.Unmarshal([]byte(reply.Result.Content[0].Text), &raw) != nil || len(raw.HeldNotices) != len(result.HeldNotices) {
				t.Fatal("bridge changed the server facts", reply)
			}
			out := reply.Result.Content[len(reply.Result.Content)-1].Text
			wantPickup := slices.Contains([]string{"omitted", "held", "current-notice"}, scenario)
			wantList := slices.Contains([]string{"omitted", "held", "current-notice", "ended", "refused", "other-run", "read-refused"}, scenario)
			if strings.Contains(out, "Held ") != wantPickup || lists != boolCount(wantList) {
				t.Fatal("bridge skipped the live check or offered stale pickup", lists, out)
			}
			if scenario == "current-notice" {
				assertBridgeCurrentNotice(t, out)
			}
			if scenario == "read-refused" && !strings.Contains(out, "Hold inspection refused.") {
				t.Fatal("bridge hid the read refusal", out)
			}
		})
	}
}

func bridgeWaitScenario(scenario string) (apicontract.WaitResult, model.LiveHold, string) {
	notice := model.HeldNotice{RunID: "deadbeef", Step: "build", NodeID: "node", PodUID: "pod", Generation: 1}
	result := apicontract.WaitResult{Run: &stepmodel.RunSummary{ID: notice.RunID, Status: stepmodel.RunRunning}, HeldNotices: []model.HeldNotice{notice}}
	hold := model.LiveHold{HeldNotice: notice, PodName: "held-pod"}
	hold.Actionable = true
	until := ""
	switch scenario {
	case "held", "any", "finished":
		until = scenario
	case "terminal":
		result.Run.Status = stepmodel.RunPassed
	case "timed-out":
		result.TimedOut = true
	case "no-notices":
		result.HeldNotices = nil
	case "current-notice":
		hold.PatchOnly = true
		hold.Guidance = "Current repair guidance."
	case "refused":
		hold.Actionable = false
	case "other-run":
		hold.RunID = "other"
	}
	return result, hold, until
}

func bridgePickupList(scenario string, hold model.LiveHold, lists *int) func(context.Context) (apicontract.HoldPage, error) {
	return func(context.Context) (apicontract.HoldPage, error) {
		*lists++
		if scenario == "read-refused" {
			return apicontract.HoldPage{}, publicerr.New(publicerr.Forbidden, "Hold inspection refused.", "Read the run.", nil)
		}
		if scenario == "ended" {
			return apicontract.HoldPage{}, nil
		}
		return apicontract.HoldPage{Holds: []model.LiveHold{hold}}, nil
	}
}

func assertBridgeCurrentNotice(t *testing.T, out string) {
	t.Helper()
	if !strings.Contains(out, "patch only; no exec") || !strings.Contains(out, "Current repair guidance.") {
		t.Fatal("bridge used the retained notice instead of the current list", out)
	}
}
