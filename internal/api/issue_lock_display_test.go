package api_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestIssueLockAccountIsAbsentFromToolSchema(t *testing.T) {
	r, err := api.Builtin(fake.Bindings())
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range listTools(t, r, admin()) {
		if tool.Name != "issue_lock" {
			continue
		}
		properties := tool.InputSchema["properties"].(apicontract.Schema)
		if len(properties) != 9 || properties["account"] != nil {
			t.Fatal("issue lock must hide account and expose worker vendor", properties)
		}
		for _, name := range []string{"agent", "host", "takeover", "release", "repos", "branches", "id", "reason", "vendor"} {
			if properties[name] == nil {
				t.Fatal("issue lock input missing", name)
			}
		}
		return
	}
	t.Fatal("issue lock missing from tools")
}
