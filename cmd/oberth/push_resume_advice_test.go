package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestResumePushAdviceReachesCLIAndMCPDisplay(t *testing.T) {
	for _, advice := range []struct{ text, before string }{
		{"No hold recorded. Fix and push with -o oberth.run=1.", "push_full_run"},
		{"Hold ended without a resume. Fix and push with -o oberth.run=1.", "push_full_run"},
		{"Assisted run failed. Fix and push with -o oberth.run=1.", "push_full_run"},
		{"No hold recorded. Fix and push with -o oberth.resume=1 to retry about 2 of 3 steps.", "push_resume"},
	} {
		t.Run(advice.before+"/"+strings.Fields(advice.text)[0], func(t *testing.T) {
			next := stepmodel.NextCall("run_logs", map[string]any{"id": "12345678"})
			next.Before = advice.before
			record := apicontract.RunRecord{Advisory: advice.text, RunSummary: stepmodel.RunSummary{ID: "12345678", Status: stepmodel.RunFailed, Ref: "refs/heads/topic", Next: next}}
			data, err := json.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			app, out, _ := fixture(t, fake.Bindings())
			if err := app.render(data, false, commonOptions{}); err != nil {
				t.Fatal(err)
			}
			block, ok := Display("run_get", data)
			if !ok {
				t.Fatal("MCP display missing")
			}
			for _, text := range []string{out.String(), block} {
				if strings.Count(strings.Join(strings.Fields(text), " "), "next: "+advice.text) != 1 || strings.Count(text, "next:") != 1 {
					t.Fatalf("want one advice line %q, got %q", advice.text, text)
				}
			}
		})
	}
}
