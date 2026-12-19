package main

import (
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

// oberth run hold stats takes one run or an RFC3339 range of run starts (#2581).
func TestHoldStatsCLIRunAndRange(t *testing.T) {
	const span = "2026-12-18T00:00:00Z/2026-12-18T06:00:00Z"
	b := fake.Bindings()
	for _, args := range [][]string{{"run", "hold", "stats", "--run", "abcdef12"}, {"run", "hold", "stats", "--since", span, "-o", "json"}} {
		app, out, diagnostic := fixture(t, b)
		if code := app.run(t.Context(), args); code != 0 {
			t.Fatal(args, code, out.String(), diagnostic.String())
		}
	}
	h := b.RunHoldStats.Handler.(*fake.Handler[apicontract.RunHoldStatsArgs, apicontract.RunHoldStats])
	inputs, _, calls := h.Observed()
	if calls != 2 || len(inputs) != 2 || inputs[0].Run != "abcdef12" || inputs[1].Since != span || inputs[1].Run != "" {
		t.Fatal(inputs, calls)
	}
}
