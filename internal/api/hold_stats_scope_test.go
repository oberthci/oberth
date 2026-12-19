package api_test

import (
	"net/url"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

// The web route and MCP carry a run or an RFC3339 range to run_hold_stats (#2581).
func TestHoldStatsRunAndRangeHTTPAndMCP(t *testing.T) {
	h := &fake.Handler[apicontract.RunHoldStatsArgs, apicontract.RunHoldStats]{Value: apicontract.RunHoldStats{AssistStats: model.AssistStats{RowCap: 1000, Repositories: []model.AssistRepoStats{}}}}
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) { b.RunHoldStats.Handler = h })
	const span = "2026-12-18T00:00:00Z/2026-12-18T06:00:00Z"
	assertSuccess(t, request(f, "GET", "/api/runs/hold-stats?run=abcdef12", nil))
	assertSuccess(t, request(f, "GET", "/api/runs/hold-stats?since="+url.QueryEscape(span), nil))
	assertSuccess(t, rpc(f, "run_hold_stats", map[string]any{"run": "abcdef12"}))
	assertSuccess(t, rpc(f, "run_hold_stats", map[string]any{"since": span}))
	inputs, _, calls := h.Observed()
	// Both transports fill the declared default window; run replaces it in the service.
	want := []apicontract.RunHoldStatsArgs{{Since: "24h", Run: "abcdef12"}, {Since: span}, {Since: "24h", Run: "abcdef12"}, {Since: span}}
	if calls != len(want) || len(inputs) != len(want) {
		t.Fatal(inputs, calls)
	}
	for i := range want {
		if inputs[i] != want[i] {
			t.Fatal(i, inputs[i], want[i])
		}
	}
}
