package api_test

import (
	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/apicontract"
	"os"
	"strings"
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
			if fields["ttl_seconds"] != nil {
				t.Errorf("%s retains ttl_seconds", tool.Name)
			}
			if fields["first_failing_line"] != nil {
				t.Errorf("%s exposes log text in holds", tool.Name)
			}
			for _, name := range []string{"remaining_seconds", "remaining_ms", "seconds_after_open", "open_by", "hold_deadline"} {
				if fields[name] == nil {
					t.Errorf("%s omits %s", tool.Name, name)
				}
			}
		}
	}
}

func TestHoldReferencesNameBothTimes(t *testing.T) {
	for _, name := range []string{"fix-resume.md", "hold-details.md"} {
		data, err := os.ReadFile("skills/oberth-ci/references/" + name)
		if err != nil {
			t.Fatal(err)
		}
		for _, field := range []string{"open_by", "seconds_after_open"} {
			if !strings.Contains(string(data), field) {
				t.Fatalf("%s omits %s", name, field)
			}
		}
	}
}
