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
	advisory := "Fix locally; push with -o oberth.resume=1 to try failed steps. Assisted; finish with a full unassisted run."
	record := apicontract.RunRecord{Advisory: advisory, RunSummary: stepmodel.RunSummary{ID: "12345678", Status: stepmodel.RunFailed, Ref: "refs/heads/topic"}}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	app, out, _ := fixture(t, fake.Bindings())
	if err := app.render(data, false, commonOptions{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(strings.Fields(out.String()), " "), advisory) {
		t.Fatal(out.String())
	}
	block, ok := Display("run_get", data)
	if !ok || !strings.Contains(strings.Join(strings.Fields(block), " "), advisory) {
		t.Fatal("MCP display lost push advice", block)
	}
}
