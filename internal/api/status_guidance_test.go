package api_test

import (
	"os"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
)

func TestUnreadyStatusDoesNotAuthorizeMaintenance(t *testing.T) {
	f := setup(t, nil)
	entry := skillManifest(t, f)
	guides := map[string]string{"served skill": readSkillText(t, f, entry.URI)}
	for _, path := range []string{"../../agent/skills/oberth/references/setup.md", "../../docs/operations.md"} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		guides[path] = string(raw)
	}
	registry, err := api.Builtin(fake.Bindings())
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range listTools(t, registry, admin()) {
		if tool.Name == "system_status" {
			guides["served status tool"] = tool.Description
		}
	}
	if _, ok := guides["served status tool"]; !ok {
		t.Fatal("status tool missing")
	}
	for name, text := range guides {
		t.Run(name, func(t *testing.T) {
			text = strings.Join(strings.Fields(text), " ")
			for _, rule := range []string{
				"Repeated not ready results never authorize an upgrade, rollback or restart.",
				"Inspect the reported component and remedy; keep observing runs in flight.",
				"Maintenance needs explicit authorization for its target and changes after reviewing active runs.",
			} {
				if !strings.Contains(text, rule) {
					t.Errorf("missing maintenance boundary: %s", rule)
				}
			}
		})
	}
}
