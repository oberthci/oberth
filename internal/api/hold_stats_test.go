package api_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestHoldStatsReadOnlyHTTPAndMCPContract(t *testing.T) {
	h := &fake.Handler[apicontract.RunHoldStatsArgs, apicontract.RunHoldStats]{Value: apicontract.RunHoldStats{AssistStats: model.AssistStats{RowCap: 1000, Repositories: []model.AssistRepoStats{}}}}
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) { b.RunHoldStats.Handler = h })
	w := request(f, "GET", "/api/runs/hold-stats?since=30d&repo=origin/team/widget&id=abcdef12&exclude_planted=true", nil)
	assertSuccess(t, w)
	var got apicontract.RunHoldStats
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.RowCap != 1000 || got.Totals.MedianRunMinutes != nil {
		t.Fatal(w.Body.String(), err)
	}
	assertSuccess(t, rpc(f, "run_hold_stats", map[string]any{"since": "2026-12-17T00:00:00Z", "until": "2026-12-19T13:37:53Z", "repo": "origin/team/widget"}))
	inputs, _, calls := h.Observed()
	if calls != 2 || len(inputs) != 2 || inputs[0].Since != "30d" || inputs[0].ID != "abcdef12" || !inputs[0].ExcludePlanted || inputs[1].Since != "2026-12-17T00:00:00Z" || inputs[1].Until != "2026-12-19T13:37:53Z" {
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
		checkHoldStatsCountSchema(t, tool.OutputSchema)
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

func checkHoldStatsCountSchema(t *testing.T, schema apicontract.Schema) {
	t.Helper()
	if schema["properties"].(apicontract.Schema)["totals"] == nil {
		t.Fatal("missing statistics result schema", schema)
	}
	totals := schema["properties"].(apicontract.Schema)["totals"].(apicontract.Schema)["properties"].(apicontract.Schema)
	for _, name := range []string{"holds_opened", "holds_not_opened", "not_opened_reasons", "holds_resumed", "holds_passed", "holds_failed", "released_holds", "expired_holds", "cancelled_while_held", "superseded_while_held", "run_count", "median_exec_sessions_per_run", "median_holds_offered_per_run", "median_resumes_per_run", "top_exec_runs", "top_hold_runs", "skew_note"} {
		if totals[name] == nil {
			t.Fatal("missing activity result schema", name)
		}
	}
	for _, old := range []string{"holds_picked_up", "holds_not_picked_up", "not_picked_up_reasons", "abandon_reasons"} {
		if totals[old] != nil {
			t.Fatal("obsolete statistics name", old)
		}
	}
	if got := totals["holds_opened"].(apicontract.Schema)["description"]; got != "Holds with a claim, look, exec or resume." {
		t.Fatal("opened meaning missing from count schema", got)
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

func TestHoldStatsVelocityWireAndSchema(t *testing.T) {
	c := model.AssistStatsCounts{Resumes: 2, StepsContinued: 2, SuccessfulContinuations: 1, MedianRunMinutes: new(6.0)}
	value := model.AssistStats{Totals: c, Repositories: []model.AssistRepoStats{{Repo: "origin/team/repo", AssistStatsCounts: c}}}
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		b.RunHoldStats.Handler = &fake.Handler[apicontract.RunHoldStatsArgs, apicontract.RunHoldStats]{Value: apicontract.RunHoldStats{AssistStats: value}}
	})
	for _, response := range []string{
		request(f, "GET", "/api/runs/hold-stats", nil).Body.String(),
		rpc(f, "run_hold_stats", map[string]any{}).Body.String(),
	} {
		if !strings.Contains(response, "steps_continued") || !strings.Contains(response, "successful_continuations") || !strings.Contains(response, "median_run_minutes") {
			t.Fatal("missing velocity result", response)
		}
		assertNoRemovedStatsFields(t, response)
	}
	router, err := api.Builtin(f.bindings)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range listTools(t, router, admin()) {
		if tool.Name != "run_hold_stats" {
			continue
		}
		raw, err := json.Marshal(tool.OutputSchema)
		if err != nil {
			t.Fatal(err)
		}
		assertNoRemovedStatsFields(t, string(raw))
		properties := tool.OutputSchema["properties"].(apicontract.Schema)
		for _, counts := range []apicontract.Schema{
			properties["totals"].(apicontract.Schema)["properties"].(apicontract.Schema),
			properties["repositories"].(apicontract.Schema)["items"].(apicontract.Schema)["properties"].(apicontract.Schema),
		} {
			for _, name := range []string{"steps_continued", "successful_continuations", "median_run_minutes", "failed_steps", "resumes"} {
				if counts[name] == nil {
					t.Fatal("missing velocity schema", name)
				}
			}
		}
		return
	}
	t.Fatal("MCP stats tool missing")
}

func assertNoRemovedStatsFields(t *testing.T, raw string) {
	t.Helper()
	for _, suffix := range []string{"seconds", "resumes", "unknown", "methods", "unknown_reasons"} {
		if strings.Contains(raw, "time_"+"saved_"+suffix) {
			t.Fatal("removed duration estimate still public", raw)
		}
	}
	if strings.Contains(raw, "median_"+"time_"+"saved_seconds") {
		t.Fatal("removed median still public", raw)
	}
}
