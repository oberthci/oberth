package main

import (
	"bytes"
	"encoding/json"
	"github.com/oberthci/oberth/internal/client"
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

func TestBridgeAndCLIShareHoldContinuationDisplay(t *testing.T) {
	for _, scenario := range []string{"held", "refused", "ended"} {
		t.Run(scenario, func(t *testing.T) {
			result := bridgeWaitResult(scenario)
			result.HoldEndCursor = 7
			if scenario == "refused" {
				result.HoldRefusals = []apicontract.HoldRefusal{{HeldNotice: result.HeldNotices[0], Reason: result.HeldNotices[0].Reason}}
			}
			b := fake.Bindings()
			b.RunWait.Handler = &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Value: result}
			var holds []model.LiveHold
			for _, n := range result.HeldNotices {
				holds = append(holds, model.LiveHold{HeldNotice: n, PodName: "example-pod"})
			}
			b.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: holds}}
			a, out, diagnostic := fixture(t, b)
			code := a.run(t.Context(), []string{"run", "wait", result.Run.ID, "--until", "held"})
			if code != 0 {
				t.Fatal(code, out.String(), diagnostic.String())
			}
			raw, _ := json.Marshal(result)
			bridged, ok := displayBridge(t.Context(), nil, client.ToolDisplay{Name: "run_wait", Result: raw, Params: json.RawMessage(`{"arguments":{"until":"held"}}`)})
			if !ok {
				t.Fatal("missing bridge display")
			}
			assertSharedHoldLines(t, out.String(), bridged)
			if scenario == "refused" && strings.Count(bridged, "Secret step follows.") != strings.Count(out.String(), "Secret step follows.") {
				t.Fatalf("refusal repeated\nCLI:%s\nbridge:%s", out.String(), bridged)
			}
		})
	}
}

func assertSharedHoldLines(t *testing.T, cli, bridge string) {
	t.Helper()
	for _, line := range strings.Split(cli, "\n") {
		shared := strings.HasPrefix(line, "Next hold:") || strings.HasPrefix(line, "Hold ended") || strings.HasPrefix(line, "Held ") || strings.HasPrefix(line, "  ")
		if shared && strings.Count(bridge, line) != strings.Count(cli, line) {
			t.Fatalf("shared line %q differs\nCLI:\n%s\nbridge:\n%s", line, cli, bridge)
		}
	}
}

func TestTaskWaitDisplayUsesTaskContinuation(t *testing.T) {
	for _, scenario := range []string{"held", "patch-only", "refused", "ended", "timed-out"} {
		t.Run(scenario, func(t *testing.T) {
			result := bridgeWaitResult(scenario)
			result.HoldEndCursor = 7
			raw, _ := json.Marshal(result)
			requireCLIHoldContinuation(t, raw)
			params := json.RawMessage(`{"taskId":"ABCDEFGHIJKLMNOPQRSTUVWXYZ"}`)
			out, ok := displayBridge(t.Context(), nil, client.ToolDisplay{Name: "run_wait", Params: params, Result: raw})
			if !ok {
				t.Fatal("missing Task display")
			}
			for _, forbidden := range []string{"Next hold: oberth", "--after-holds", "--hold-end-cursor"} {
				if strings.Contains(out, forbidden) {
					t.Fatal("Task display printed CLI continuation", out)
				}
			}
			_, call, found := strings.Cut(out, "Next hold: run_wait ")
			if !found {
				t.Fatal("Task continuation missing or repeated", out)
			}
			var args apicontract.RunWaitArgs
			want := apicontract.RunWaitArgs{ID: result.Run.ID, Until: "held", AfterTask: "ABCDEFGHIJKLMNOPQRSTUVWXYZ"}
			if err := json.Unmarshal([]byte(strings.Split(call, "\n")[0]), &args); err != nil || !reflect.DeepEqual(args, want) {
				t.Fatal("wrong Task continuation", out, err)
			}
		})
	}
}

func requireCLIHoldContinuation(t *testing.T, raw json.RawMessage) {
	t.Helper()
	var cli bytes.Buffer
	a := application{out: &cli}
	if err := a.nextHoldCommand(raw, true, nil, ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cli.String(), "Next hold: oberth run wait deadbeef --until held --after-holds ") || !strings.Contains(cli.String(), "--hold-end-cursor 7") {
		t.Fatal("CLI lost its cursor continuation", cli.String())
	}
}
