package installer

import (
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
)

func TestRunClassChoicesFollowActualRollbackChartContract(t *testing.T) {
	ch, err := loader.Load("testdata/oberth-v0.30.17.tgz")
	if err != nil {
		t.Fatal(err)
	}
	values, err := declaredChartValues(ch, map[string]any{"runs": map[string]any{"parallel": 4, "sizing": map[string]any{"allocatableMilliCPU": 10500, "nonRunMilliCPU": 1100, "typicalPodMilliCPU": []any{2000, 500, 500}}, "priorityClasses": map[string]any{"release": 10000}}, "runPolicy": map[string]any{"enabled": false}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Render(ch, values, "oberth"); err != nil {
		t.Fatal("prior chart rejected later nested choices", err)
	}
	if len(values["runs"].(map[string]any)) != 1 || values["runs"].(map[string]any)["parallel"] != 4 {
		t.Fatal("rollback lost the selected cap")
	}
}
