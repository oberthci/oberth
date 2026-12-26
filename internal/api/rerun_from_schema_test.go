package api_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRerunFromOfferSchemaAndOmission(t *testing.T) {
	registry, err := api.Builtin(setup(t, nil).bindings)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range listTools(t, registry, admin()) {
		if tool.Name != "run_get" && tool.Name != "run_list" {
			continue
		}
		fields := tool.OutputSchema["properties"].(apicontract.Schema)
		if tool.Name == "run_list" {
			fields = fields["runs"].(apicontract.Schema)["items"].(apicontract.Schema)["properties"].(apicontract.Schema)
		}
		fields = fields["steps"].(apicontract.Schema)["items"].(apicontract.Schema)["properties"].(apicontract.Schema)
		raw, _ := json.Marshal(fields["rerun_from"])
		if !strings.Contains(string(raw), `"type":"boolean"`) {
			t.Fatal(tool.Name, string(raw))
		}
	}
	for _, h := range []stepmodel.RunStep{{}, {RerunFrom: true}} {
		raw, err := json.Marshal(h)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "rerun_from") != h.RerunFrom {
			t.Fatal(string(raw))
		}
	}
}

func TestHoldListSchemaNamesProducerChoices(t *testing.T) {
	registry, err := api.Builtin(setup(t, nil).bindings)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range listTools(t, registry, admin()) {
		if tool.Name != "run_hold_list" {
			continue
		}
		fields := tool.OutputSchema["properties"].(apicontract.Schema)
		row := fields["holds"].(apicontract.Schema)["items"].(apicontract.Schema)["properties"].(apicontract.Schema)
		raw, _ := json.Marshal(row["from_steps"])
		if !strings.Contains(string(raw), `"type":"array"`) || !strings.Contains(string(raw), `"type":"string"`) {
			t.Fatal(string(raw))
		}

		return
	}
	t.Fatal("missing run_hold_list")
}
