package installer

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/release"
)

func TestResourceOriginsRetainChoicesAndResetIndividualFields(t *testing.T) {
	for _, component := range []struct{ name, prefix string }{
		{"server", "resources"}, {"controller", "argoNative.controller.resources"},
		{"executor", "argoNative.executor.resources"}, {"store", "storeNative.server.resources"},
	} {
		t.Run(component.name, func(t *testing.T) {
			old := resourceDefaultChart(t, "250m")
			choices, err := resolve(Choices{Context: "test", Namespace: "oberth", URL: "https://ci.example"}, "ci.example")
			if err != nil {
				t.Fatal(err)
			}
			choices.Values = resourceChoicesForTest(t, `{"`+component.name+`":{"requests":{"cpu":"500m","memory":"2Gi"},"limits":{"memory":"3Gi"}}}`)
			stored, err := values(Release{chart: old}, choices, nil)
			if err != nil {
				t.Fatal(err)
			}
			target := resourceDefaultChart(t, "1")
			choices.Values = nil
			upgraded, err := values(Release{chart: target}, choices, stored)
			if err != nil {
				t.Fatal(err)
			}
			explicit, _ := resourceField(upgraded, component.prefix)
			original, _ := resourceField(stored, component.prefix)
			if !reflect.DeepEqual(explicit, original) {
				t.Fatal("resource choices changed", explicit, original)
			}
			reset := resourceResetFixture{target: target, choices: choices, stored: stored, component: component.name, prefix: component.prefix}
			reset.assertIndividualReset(t)
			reset.assertComponentReset(t)
		})
	}
}

type resourceResetFixture struct {
	target            *chart.Chart
	choices           Choices
	stored            map[string]any
	component, prefix string
}

func (f resourceResetFixture) assertIndividualReset(t *testing.T) {
	t.Helper()
	f.choices.Values = resourceChoicesForTest(t, `{"`+f.component+`":{"requests":{"cpu":null}}}`)
	reset, err := values(Release{chart: f.target}, f.choices, f.stored)
	if err != nil {
		t.Fatal(err)
	}
	if _, present := resourceField(operatorValues(reset), f.prefix+".requests.cpu"); present {
		t.Fatal("reset CPU remains an override")
	}
	resolved, err := inputs(f.target, reset, "oberth")
	if err != nil {
		t.Fatal(err)
	}
	memory, _ := resourceField(resolved, f.prefix+".requests.memory")
	limit, _ := resourceField(resolved, f.prefix+".limits.memory")
	if memory != "2Gi" || limit != "3Gi" {
		t.Fatal("reset lost unrelated choices", resolved)
	}
}

func (f resourceResetFixture) assertComponentReset(t *testing.T) {
	t.Helper()
	f.choices.Values = resourceChoicesForTest(t, `{"`+f.component+`":null}`)
	reset, err := values(Release{chart: f.target}, f.choices, f.stored)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := inputs(f.target, reset, "oberth")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := resourceField(resolved, f.prefix)
	want, _ := resourceField(f.target.Values, f.prefix)
	if !reflect.DeepEqual(got, want) {
		t.Fatal("component reset kept a resource choice", got, want)
	}
}

func TestResourceOriginsLeaveNativeHistoryAndHistoricalResourcesUnchanged(t *testing.T) {
	old := resourceDefaultChart(t, "250m")
	config, err := inputs(old, nil, "oberth")
	if err != nil {
		t.Fatal(err)
	}
	delete(config, "resourceOrigins")
	record := &release.Release{Name: "oberth", Namespace: "oberth", Version: 1, Chart: old, Config: config,
		Info: &release.Info{Status: release.StatusDeployed}, Labels: revisionLabels(ChartRequest{Chart: old, Local: true})}
	before, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	historical, err := readRevision(record, "oberth")
	if err != nil {
		t.Fatal(err)
	}
	after, err := json.Marshal(record)
	if err != nil || string(before) != string(after) {
		t.Fatal("history read mutated the native record", err)
	}
	for _, keep := range []bool{false, true} {
		choices, err := resolve(Choices{Context: "test", Namespace: "oberth", URL: "https://ci.example", keepAdministrator: keep}, "ci.example")
		if err != nil {
			t.Fatal(err)
		}
		selected, err := values(Release{chart: old}, choices, historical.Values)
		if err != nil {
			t.Fatal(err)
		}
		resolved, err := inputs(old, selected, "oberth")
		if err != nil {
			t.Fatal(err)
		}
		for _, prefix := range []string{"resources", "argoNative.controller.resources", "storeNative.server.resources"} {
			got, _ := resourceField(resolved, prefix)
			want, _ := resourceField(config, prefix)
			if !reflect.DeepEqual(got, want) {
				t.Fatal("historical resource changed", prefix, got, want)
			}
		}
	}
}

func TestResourceDefaultCanBeExplicitlySelectedOnUpgrade(t *testing.T) {
	old := resourceDefaultChart(t, "500m")
	choices, err := resolve(Choices{Context: "test", Namespace: "oberth", URL: "https://ci.example"}, "ci.example")
	if err != nil {
		t.Fatal(err)
	}
	stored, err := values(Release{chart: old}, choices, nil)
	if err != nil {
		t.Fatal(err)
	}
	choices.Values, err = ResourceChoices(`{"server":{"requests":{"cpu":"500m"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	stored, err = values(Release{chart: old}, choices, stored)
	if err != nil {
		t.Fatal(err)
	}
	choices.Values = nil
	target := resourceDefaultChart(t, "750m")
	selected, err := values(Release{chart: target}, choices, stored)
	if err != nil {
		t.Fatal(err)
	}
	cpu, _ := resourceField(selected, "resources.requests.cpu")
	if cpu != "500m" {
		t.Fatal("explicit selection of the default was lost", cpu)
	}
}

func TestResourceDefaultsUseSourceChartFactsForEveryComponent(t *testing.T) {
	old := resourceDefaultChart(t, "300m")
	stored, err := inputs(old, nil, "oberth")
	if err != nil {
		t.Fatal(err)
	}
	delete(stored, "resourceOrigins")
	record := &release.Release{Name: "oberth", Namespace: "oberth", Version: 1, Chart: old, Config: stored,
		Info: &release.Info{Status: release.StatusDeployed}, Labels: revisionLabels(ChartRequest{Chart: old, Local: true})}
	history, err := readRevision(record, "oberth")
	if err != nil {
		t.Fatal(err)
	}
	target := resourceDefaultChart(t, "500m")
	for path, replacement := range map[string]any{
		"resources.requests":                       map[string]any{"cpu": "500m", "memory": "2Gi"},
		"argoNative.controller.resources.requests": map[string]any{"cpu": "200m", "memory": "1Gi"},
		"storeNative.server.resources.requests":    map[string]any{"cpu": "100m", "memory": "256Mi"},
		"storeNative.server.resources.limits":      map[string]any{"memory": "1Gi"},
	} {
		parts := strings.Split(path, ".")
		parent, _ := resourceField(target.Values, strings.Join(parts[:len(parts)-1], "."))
		parent.(map[string]any)[parts[len(parts)-1]] = replacement
	}
	choices, err := resolve(Choices{Context: "test", Namespace: "oberth", URL: "https://ci.example"}, "ci.example")
	if err != nil {
		t.Fatal(err)
	}
	selected, err := values(Release{chart: target}, choices, history.Values)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"resources", "argoNative.controller.resources", "storeNative.server.resources"} {
		got, _ := resourceField(selected, path)
		want, _ := resourceField(target.Values, path)
		if !reflect.DeepEqual(got, want) {
			t.Fatal("source default was retained as a choice", path, got, want)
		}
	}
}

func TestResourceOriginsFollowHistoricalChartSchema(t *testing.T) {
	old := resourceDefaultChart(t, "250m")
	var schema map[string]any
	if err := json.Unmarshal(old.Schema, &schema); err != nil {
		t.Fatal(err)
	}
	delete(schema["properties"].(map[string]any), "resourceOrigins")
	var err error
	old.Schema, err = json.Marshal(schema)
	if err != nil {
		t.Fatal(err)
	}
	old.Raw = nil // Native historical charts have no original Raw files.
	values := map[string]any{"resourceOrigins": map[string]any{"resources.requests.cpu": "default"}}
	resolved, err := inputs(old, values, "oberth")
	if err != nil {
		t.Fatal(err)
	}
	if _, present := resolved["resourceOrigins"]; present {
		t.Fatal("new provenance was injected into an older schema")
	}
	if _, err = Render(old, values, "oberth"); err != nil {
		t.Fatal("historical rendering failed", err)
	}
	// Charts without native dependencies use the same generated-key boundary.
	earlier := *old
	earlier.Values = copyValues(old.Values)
	delete(earlier.Values, "pipeline")
	resolved, err = inputs(&earlier, values, "oberth")
	if err != nil {
		t.Fatal(err)
	}
	if _, present := resolved["resourceOrigins"]; present {
		t.Fatal("provenance escaped the non-native chart schema")
	}
}

func TestHistoricalDefaultAndEqualExplicitCPUHaveIdenticalStoredValues(t *testing.T) {
	old := resourceDefaultChart(t, "250m")
	explicit, err := ResourceChoices(`{"server":{"requests":{"cpu":"250m"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	_, defaults, err := preparedChart(old, nil, "oberth")
	if err != nil {
		t.Fatal(err)
	}
	_, chosen, err := preparedChart(old, explicit, "oberth")
	if err != nil {
		t.Fatal(err)
	}
	delete(defaults, "resourceOrigins")
	delete(chosen, "resourceOrigins")
	if !reflect.DeepEqual(defaults, chosen) {
		t.Fatal("fixture does not reproduce the historical provenance ambiguity")
	}
}

func TestResourceOriginsRollbackReplacesTargetChoices(t *testing.T) {
	source := resourceDefaultChart(t, "500m")
	choices, err := resolve(Choices{Context: "test", Namespace: "oberth", URL: "https://ci.example"}, "ci.example")
	if err != nil {
		t.Fatal(err)
	}
	choices.Values = resourceChoicesForTest(t, `{"server":{"requests":{"memory":"2Gi"}}}`)
	recorded, err := values(Release{chart: source}, choices, nil)
	if err != nil {
		t.Fatal(err)
	}
	target := resourceDefaultChart(t, "1")
	choices.Values = resourceChoicesForTest(t, `{"server":{"requests":{"cpu":"750m","memory":"3Gi"}}}`)
	current, err := values(Release{chart: target}, choices, recorded)
	if err != nil {
		t.Fatal(err)
	}
	choices.Values, choices.replaceValues, choices.keepAdministrator = operatorValues(recorded), true, true
	rolled, err := values(Release{chart: source}, choices, current)
	if err != nil {
		t.Fatal(err)
	}
	cpu, _ := resourceField(rolled, "resources.requests.cpu")
	memory, _ := resourceField(rolled, "resources.requests.memory")
	if cpu != "500m" || memory != "2Gi" {
		t.Fatal("rollback lost source resources", cpu, memory)
	}
	choices.Values, choices.replaceValues, choices.keepAdministrator = nil, false, false
	upgraded, err := values(Release{chart: target}, choices, rolled)
	if err != nil {
		t.Fatal(err)
	}
	cpu, _ = resourceField(upgraded, "resources.requests.cpu")
	memory, _ = resourceField(upgraded, "resources.requests.memory")
	if cpu != "1" || memory != "2Gi" {
		t.Fatal("rollback retained target origins instead of source choices", cpu, memory)
	}
}
