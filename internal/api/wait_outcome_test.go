package api_test

import (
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
	if !strings.Contains(w.Body.String(), "server wait limit reached; call again") {
		t.Fatal(w.Body.String())
	}
	inputs, _, calls := f.bindings.RunWait.Handler.(*fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]).Observed()
	if calls != 1 || len(inputs) != 1 || inputs[0].TimeoutS != 600 {
		t.Fatal("server cap changed", inputs, calls)
	}
}
