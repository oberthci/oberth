package api_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestMCPRunWaitReturnsFailedAndCancelledRunsWithoutRefusal(t *testing.T) {
	for _, status := range []stepmodel.RunStatus{stepmodel.RunFailed, stepmodel.RunCancelled} {
		t.Run(string(status), func(t *testing.T) {
			f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
				b.RunWait.Handler = &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Value: apicontract.WaitResult{Run: &stepmodel.RunSummary{ID: "deadbeef", Status: status}}}
			})
			created := rpc(f, "run_wait", map[string]any{"id": "deadbeef"})
			w := taskRequest(f, "tasks/get", map[string]any{"taskId": createdTaskID(t, created)}, true)
			assertSuccess(t, w)
			if !strings.Contains(w.Body.String(), `"status":"`+string(status)+`"`) {
				t.Fatal("run outcome missing from MCP result", w.Body.String())
			}
		})
	}
}

func TestMCPRunWaitExplainsServerWaitLimit(t *testing.T) {
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		b.RunWait.Handler = &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Value: apicontract.WaitResult{TimedOut: true}}
	})
	w := taskRequest(f, "tools/call", map[string]any{"name": "run_wait", "arguments": map[string]any{"id": "deadbeef", "timeout_s": 1800}}, false)
	assertSuccess(t, w)
	if !strings.Contains(w.Body.String(), "timed_out:true: call again with returned cursors.") {
		t.Fatal(w.Body.String())
	}
	inputs, _, calls := f.bindings.RunWait.Handler.(*fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]).Observed()
	if calls != 1 || len(inputs) != 1 || inputs[0].TimeoutS != 600 {
		t.Fatal("server cap changed", inputs, calls)
	}
}

func TestWaitTimeoutRuleSharedByEveryWaitAnswer(t *testing.T) {
	rules := map[string]string{"run_wait": apicontract.WaitTimeoutGuidance, "events_wait": apicontract.WaitTimeoutGuidance, "commit_wait": "timed_out:true: call again.", "promote_status": "timed_out:true: call again."}
	for _, timeout := range []bool{false, true} {
		f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
			b.RunWait.Handler = &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Value: apicontract.WaitResult{TimedOut: timeout}}
			b.CommitWait.Handler = &fake.Handler[apicontract.WaitArgs, apicontract.WaitResult]{Value: apicontract.WaitResult{TimedOut: timeout}}
			b.PromoteStatus.Handler = &fake.Handler[apicontract.PromoteStatusArgs, apicontract.PromotionWaitResult]{Value: apicontract.PromotionWaitResult{TimedOut: timeout}}
			b.EventsWait.Handler = &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{Value: apicontract.EventResult{TimedOut: timeout}}
		})
		for _, name := range []string{"run_wait", "commit_wait", "promote_status", "events_wait"} {
			args := map[string]any{"timeout_s": 1}
			if name != "events_wait" {
				args["id"] = "12345678"
			}
			w := taskRequest(f, "tools/call", map[string]any{"name": name, "arguments": args}, false)
			assertSuccess(t, w)
			var reply struct {
				Result struct {
					Content           []struct{ Text string }
					StructuredContent struct {
						TimedOut bool `json:"timed_out"`
					}
				}
			}
			if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
				t.Fatal(err)
			}
			want := 1
			if timeout {
				want++
			}
			if len(reply.Result.Content) != want || reply.Result.StructuredContent.TimedOut != timeout {
				t.Fatal(name, timeout, w.Body.String())
			}
			if timeout && reply.Result.Content[1].Text != rules[name] {
				t.Fatal("timeout answer differs from tool guidance", name, w.Body.String())
			}
		}
	}
}
