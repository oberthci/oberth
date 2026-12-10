package api_test

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestHoldStatsReadOnlyHTTPAndMCPContract(t *testing.T) {
	h := &fake.Handler[apicontract.RunHoldStatsArgs, apicontract.RunHoldStats]{Value: apicontract.RunHoldStats{AssistStats: model.AssistStats{RowCap: 1000, Repositories: []model.AssistRepoStats{}}}}
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) { b.RunHoldStats.Handler = h })
	w := request(f, "GET", "/api/runs/hold-stats?since=30d&repo=origin/team/widget", nil)
	assertSuccess(t, w)
	var got apicontract.RunHoldStats
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.RowCap != 1000 || got.Totals.TimeSavedSeconds != nil {
		t.Fatal(w.Body.String(), err)
	}
	assertSuccess(t, rpc(f, "run_hold_stats", map[string]any{"since": "7d", "repo": "origin/team/widget"}))
	inputs, _, calls := h.Observed()
	if calls != 2 || len(inputs) != 2 || inputs[0].Since != "30d" || inputs[1].Since != "7d" {
		t.Fatal(inputs, calls)
	}
	checkHoldStatsDeclaration(t, f)
}

func checkHoldStatsDeclaration(t *testing.T, f *fixture) {
	t.Helper()
	r, err := api.Builtin(f.bindings)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tool := range listTools(t, r, admin()) {
		if tool.Name != "run_hold_stats" {
			continue
		}
		found = true
		if tool.OutputSchema["properties"].(apicontract.Schema)["totals"] == nil {
			t.Fatal("missing statistics result schema", tool)
		}
		totals := tool.OutputSchema["properties"].(apicontract.Schema)["totals"].(apicontract.Schema)["properties"].(apicontract.Schema)
		for _, name := range []string{"holds_picked_up", "holds_not_picked_up", "not_picked_up_reasons", "cancelled_while_held", "superseded_while_held", "run_count", "median_exec_sessions_per_run", "median_holds_offered_per_run", "median_resumes_per_run", "top_exec_runs", "top_hold_runs", "skew_note"} {
			if totals[name] == nil {
				t.Fatal("missing activity result schema", name)
			}
		}
	}
	if !found {
		t.Fatal("MCP stats tool missing")
	}
	for _, d := range apicontract.Definitions(f.bindings) {
		if d.Name == "run_hold_stats" && (d.Mutation || d.Access != apicontract.Read) {
			t.Fatal("stats must use run read authority", d)
		}
	}
}

func TestCancelSupersedingPushMCP(t *testing.T) {
	h := &fake.Handler[apicontract.RunCancelArgs, apicontract.Receipt]{Value: apicontract.Receipt{ID: "12345678"}}
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) { b.RunCancel.Handler = h })
	assertSuccess(t, rpc(f, "run_cancel", map[string]any{"id": "12345678", "superseded_by": "abcdef12"}))
	inputs, _, calls := h.Observed()
	if calls != 1 || len(inputs) != 1 {
		t.Fatal("cancel not dispatched", inputs, calls)
	}
	if inputs[0].SupersededBy != "abcdef12" {
		t.Fatal("superseding run lost", inputs)
	}
}
