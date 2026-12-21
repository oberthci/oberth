package api_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestRunListSchemaNamesViewsAndLiveHolds(t *testing.T) {
	registry, err := api.Builtin(fake.Bindings())
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range listTools(t, registry, admin()) {
		if tool.Name != "run_list" {
			continue
		}
		properties := tool.InputSchema["properties"].(apicontract.Schema)
		if properties["query"].(apicontract.Schema)["description"] != "All words in repo, branch, message, run ID or commit." {
			t.Fatal("query guidance differs across callers")
		}
		since := properties["since"].(apicontract.Schema)["description"]
		if since != "Created since this RFC3339 instant. For failed-today and passed-today, finished since this instant." {
			t.Fatalf("run_list since schema: %v", since)
		}
		view := properties["view"].(apicontract.Schema)
		description := view["description"].(string)
		for _, want := range []string{"all, running, held, failed-today or passed-today", "open cycles"} {
			if !strings.Contains(description, want) {
				t.Errorf("run_list view schema omits %q: %s", want, description)
			}
		}
		if view["type"] != "string" || view["default"] != "all" || len(properties) != 16 {
			t.Fatal("run_list input shape changed", tool.InputSchema)
		}
		return
	}
	t.Fatal("run_list missing from MCP tools")
}
