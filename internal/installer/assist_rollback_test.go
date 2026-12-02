package installer

import (
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
)

func TestAssistChoicesFollowActualRollbackChartContract(t *testing.T) {
	for _, version := range []string{"v0.30.14", "v0.30.15", "v0.30.17"} {
		t.Run(version, func(t *testing.T) {
			ch, err := loader.Load("testdata/oberth-" + version + ".tgz")
			if err != nil {
				t.Fatal(err)
			}
			values, err := declaredChartValues(ch, map[string]any{"assist": map[string]any{"default_on": true, "default_ttl_seconds": 60, "ttl_seconds": 60}})
			if err != nil {
				t.Fatal(err)
			}
			assist := values["assist"].(map[string]any)
			if _, exists := assist["default_on"]; exists {
				t.Fatal("undeclared assist default reached the old chart")
			}
			if _, exists := assist["default_ttl_seconds"]; exists {
				t.Fatal("undeclared default hold TTL reached the old chart")
			}
			if assist["ttl_seconds"] != 60 {
				t.Fatal("rollback lost the selected assist TTL", assist)
			}
			if _, err := Render(ch, values, "oberth"); err != nil {
				t.Fatal("prior chart rejected later assist choices", err)
			}
		})
	}
}
