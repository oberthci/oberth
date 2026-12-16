package api_test

import (
	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
	"strings"
	"testing"
)

func TestRunNextPreservedAcrossHTTPAndMCP(t *testing.T) {
	next := stepmodel.NextCall("run_logs", map[string]any{"id": "12345678"})
	run := apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "12345678", Status: stepmodel.RunFailed, Next: next, Failure: &stepmodel.FailureRecord{Name: "unit tests"}}}
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: run}
		b.RunList.Handler = &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{Value: apicontract.RunPage{Runs: []apicontract.RunRecord{run}}}
	})
	for _, path := range []string{"/api/runs/12345678", "/api/runs"} {
		reply := request(f, "GET", path, nil)
		if reply.Code != 200 || !strings.Contains(reply.Body.String(), `"next":{"name":"run_logs"`) || !strings.Contains(reply.Body.String(), `"failed_step_name":"unit tests"`) {
			t.Fatal(path, reply.Code, reply.Body.String())
		}
	}
	// The normal MCP tool result retains the same JSON field.
	reply := rpc(f, "run_get", map[string]any{"id": "12345678"})
	if reply.Code != 200 || !strings.Contains(reply.Body.String(), "run_logs") {
		t.Fatal(reply.Code, reply.Body.String())
	}
}
