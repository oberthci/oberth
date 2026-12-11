package api_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestRunListGuidancePreservesFilterSemantics(t *testing.T) {
	registry, err := api.Builtin(fake.Bindings())
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range listTools(t, registry, admin()) {
		if tool.Name != "run_list" {
			continue
		}
		properties := tool.InputSchema["properties"].(apicontract.Schema)
		for field, phrase := range map[string]string{"view": "running excludes open cycles", "ref_glob": "before paging", "upstreams": "before paging"} {
			description := properties[field].(apicontract.Schema)["description"].(string)
			if !strings.Contains(description, phrase) {
				t.Fatalf("%s guidance lost %q: %s", field, phrase, description)
			}
		}
		return
	}
	t.Fatal("run_list tool absent")
}
