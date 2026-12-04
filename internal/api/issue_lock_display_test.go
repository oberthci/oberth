package api_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestIssueLockIdentityIsAbsentFromToolSchema(t *testing.T) {
	r, err := api.Builtin(fake.Bindings())
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range listTools(t, r, admin()) {
		if tool.Name != "issue_lock" {
			continue
		}
		properties := tool.InputSchema["properties"].(apicontract.Schema)
		if len(properties) != 2 || properties["id"] == nil || properties["reason"] == nil {
			t.Fatal("issue lock exposes display identity arguments", properties)
		}
		return
	}
	t.Fatal("issue lock missing from tools")
}
