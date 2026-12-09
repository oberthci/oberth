package installer

import (
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
)

func TestAutomaticSizingSurvivesNativeValueCoalescing(t *testing.T) {
	ch, err := loader.Load("../../charts/oberth")
	if err != nil {
		t.Fatal(err)
	}
	values, err := RunSizingChoices(`{"allocatableMilliCPU":10500,"nonRunMilliCPU":1100,"typicalPodMilliCPU":[2000,500,500]}`)
	if err != nil {
		t.Fatal(err)
	}
	// Helm receives prepared values and coalesces nils before persisting Config.
	// A derived value must never replace the nullable user override in that record.
	for _, want := range []int{2, 4, 2} {
		var prepared map[string]any
		_, prepared, err = preparedChart(ch, values, "oberth")
		if err != nil {
			t.Fatal(err)
		}
		runs := prepared["runs"].(map[string]any)
		if runs["parallel"] != nil || number(runs["effectiveParallel"]) != want {
			t.Fatal("prepared chart froze automatic sizing as an override", runs, want)
		}
		coalesced, err := chartutil.CoalesceValues(ch, prepared)
		if err != nil {
			t.Fatal(err)
		}
		values = coalesced.AsMap()
		runs = values["runs"].(map[string]any)
		sizing := runs["sizing"].(map[string]any)
		sizing["allocatableMilliCPU"] = 16500
		if want == 4 {
			sizing["allocatableMilliCPU"] = 10500
		}
		runs["effectiveParallel"] = 9999 // Recomputed even from persisted/generated input.
	}
}

func TestHistoricalSizingDoesNotInjectNewChartFields(t *testing.T) {
	ch, err := loader.Load("../../charts/oberth")
	if err != nil {
		t.Fatal(err)
	}

	// Historical charts retain their original control requests.
	ch.Values["resources"] = map[string]any{"requests": map[string]any{"cpu": "250m", "memory": "1Gi"}}

	for _, tc := range []struct {
		sized          bool
		parallel, want any
	}{
		{false, nil, 4}, {false, 0, 0}, {false, 2, 2}, {false, 8, 8},
		{true, nil, 3}, {true, 0, 3}, {true, 2, 2}, {true, 8, 3},
	} {
		overrides, err := RunSizingChoices(`{"allocatableMilliCPU":10500,"nonRunMilliCPU":1100,"typicalPodMilliCPU":[2000,500,500]}`)
		if err != nil {
			t.Fatal(err)
		}
		values := merge(ch.Values, overrides)
		runs := values["runs"].(map[string]any)
		delete(runs, "effectiveParallel")
		runs["parallel"] = tc.parallel
		contract := map[string]any{"parallel": 4}
		if tc.sized {
			contract["sizing"] = nil
		}
		got, err := sizedRunValues(values, contract)
		if err != nil {
			t.Fatal(err)
		}
		runs = got["runs"].(map[string]any)
		if runs["parallel"] != tc.want || runs["effectiveParallel"] != nil {
			t.Fatal("historical chart contract changed", tc, runs)
		}
	}
}
