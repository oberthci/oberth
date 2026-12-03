package installer_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	"helm.sh/helm/v3/pkg/chart/loader"
)

func TestObservationRetentionChoiceSurvivesUpgrade(t *testing.T) {
	f := setup(t)
	f.choices.Values = map[string]any{"observations": map[string]any{"retainedPerIdentity": 2048}}
	apply(t, f, prepare(t, f))
	f.choices = installer.Choices{Context: "test"}
	apply(t, f, prepare(t, f))
	values := f.charts.Applies[len(f.charts.Applies)-1].Values
	if values["observations"].(map[string]any)["retainedPerIdentity"] != 2048 {
		t.Fatal("upgrade lost retention choice", values["observations"])
	}
}

func TestObservationRetentionChartRejectsInvalidSettings(t *testing.T) {
	ch, err := loader.Load(chartPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []any{nil, 0, -1, 65537, "2", 1.5} {
		if _, err := installer.Render(ch, map[string]any{"observations": map[string]any{"retainedPerIdentity": value}}, "oberth"); err == nil {
			t.Fatal("chart accepted invalid retention", value)
		}
	}
}
