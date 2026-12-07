package api_test

import (
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestAbandonMCPRequiresCategory(t *testing.T) {
	h := &fake.Handler[apicontract.RunHoldAbandonArgs, apicontract.Receipt]{}
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) { b.RunHoldAbandon.Handler = h })
	r, err := api.Builtin(f.bindings)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tool := range listTools(t, r, admin()) {
		if tool.Name == "run_hold_abandon" {
			found = true
			if !slices.Contains(tool.InputSchema["required"].([]string), "category") {
				t.Fatal("category is not required", tool.InputSchema)
			}
		}
	}
	if !found {
		t.Fatal("abandon tool missing")
	}
	rpc(f, "run_hold_abandon", map[string]any{"id": "11111111"})
	_, _, calls := h.Observed()
	if calls != 0 {
		t.Fatal("missing category reached handler")
	}
	assertSuccess(t, rpc(f, "run_hold_abandon", map[string]any{"id": "11111111", "category": "outside-container", "reason": "change runner image"}))
	inputs, _, calls := h.Observed()
	if calls != 1 || len(inputs) != 1 || inputs[0].Category != "outside-container" || inputs[0].Reason != "change runner image" {
		t.Fatal(inputs, calls)
	}
}
