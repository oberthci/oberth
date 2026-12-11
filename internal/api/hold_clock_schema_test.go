package api_test

import (
	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/apicontract"
	"testing"
)

func TestHoldClockSchemaMatchesWire(t *testing.T) {
	f := setup(t, nil)
	registry, err := api.Builtin(f.bindings)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range listTools(t, registry, admin()) {
		switch tool.Name {
		case "run_hold_list", "run_get", "run_list":
			schema := tool.OutputSchema["properties"].(apicontract.Schema)
			if tool.Name == "run_list" {
				schema = schema["runs"].(apicontract.Schema)["items"].(apicontract.Schema)["properties"].(apicontract.Schema)
			}
			fields := schema["holds"].(apicontract.Schema)["items"].(apicontract.Schema)["properties"].(apicontract.Schema)
			for _, name := range []string{"remaining_seconds", "remaining_ms", "ttl_seconds"} {
				if fields[name] == nil {
					t.Errorf("%s omits %s", tool.Name, name)
				}
			}
		}
	}
}
