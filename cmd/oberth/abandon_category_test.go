package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestHoldReleaseCLIRequiresCategory(t *testing.T) {
	row, _, found := findCommand(commands(), []string{"run", "hold", "release"})
	if !found {
		t.Fatal("release command missing")
	}
	_, problems := toolArgs(t.Context(), row, []string{"11111111"}, strings.NewReader(""), nil)
	if len(problems) == 0 {
		t.Fatal("missing category accepted")
	}
	b := fake.Bindings()
	h := &fake.Handler[apicontract.RunHoldAbandonArgs, apicontract.Receipt]{}
	b.RunHoldAbandon.Handler = h
	app, out, diagnostic := fixture(t, b)
	if code := app.run(t.Context(), []string{"run", "hold", "release", "11111111", "--category", "outside-container", "--reason", "change runner image"}); code != 0 {
		t.Fatal(code, out.String(), diagnostic.String())
	}
	inputs, _, calls := h.Observed()
	raw, _ := json.Marshal(inputs)
	if calls != 1 || !strings.Contains(string(raw), `"category":"outside-container"`) || !strings.Contains(string(raw), `"reason":"change runner image"`) {
		t.Fatal("category not forwarded", string(raw), calls)
	}
}

func TestHoldStatsAbandonCategories(t *testing.T) {
	for _, detail := range []bool{false, true} {
		value := map[string]any{"totals": map[string]any{"released_holds": 2, "abandon_reasons": []map[string]any{{"reason": "outside-container", "count": 1}, {"reason": "unknown", "count": 1}}}}
		var out strings.Builder
		if err := renderHoldStats(&out, value, detail); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"Abandon outside-container: 1\n", "Abandon unknown: 1\n"} {
			if !strings.Contains(out.String(), want) {
				t.Fatal("abandon breakdown disclosure", out.String())
			}
		}
	}
}
