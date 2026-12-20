package installer

import (
	"io"
	"reflect"
	"testing"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	kubefake "helm.sh/helm/v3/pkg/kube/fake"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
	"sigs.k8s.io/yaml"
)

func TestResourceDefaultsUpgradeFromNativeHistory(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, oldCPU, authored, cpu, memory string
		historical                          bool
	}{
		{"historical default", "250m", "", "3", "1Gi", true},
		{"historical explicit CPU", "250m", `{"server":{"requests":{"cpu":"750m"}}}`, "750m", "1Gi", true},
		{"historical partial choice", "250m", `{"server":{"requests":{"memory":"2Gi"}}}`, "3", "2Gi", true},
		{"default", "250m", "", "3", "1Gi", false},
		{"explicit same as old default", "250m", `{"server":{"requests":{"cpu":"250m"}}}`, "250m", "1Gi", false},
		{"released default", "500m", "", "3", "1Gi", false},
		{"released explicit default", "500m", `{"server":{"requests":{"cpu":"500m"}}}`, "500m", "1Gi", false},
		{"released partial choice", "500m", `{"server":{"requests":{"memory":"2Gi"}}}`, "3", "2Gi", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			old := resourceDefaultChart(t, tc.oldCPU)
			port := resourceDefaultPort()
			request := ChartRequest{Local: true, Chart: old, Namespace: "oberth", Values: resourceChoicesForTest(t, tc.authored)}
			installResourceHistory(t, port, request, tc.historical)
			target, err := loader.Load("../../charts/oberth")
			if err != nil {
				t.Fatal(err)
			}
			for round := 0; round < 2; round++ {
				next := nativeResourceUpgrade(t, port, target)
				got, _ := resourceField(next.Values, "resources.requests")
				want := map[string]any{"cpu": tc.cpu, "memory": tc.memory}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("ordinary upgrade requests=%v, want %v", got, want)
				}
				t.Logf("round %d: server requests=%v", round+1, got)
				if err := port.Preview(t.Context(), next); err != nil {
					t.Fatal(err)
				}
				if err := port.Apply(t.Context(), next); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func resourceChoicesForTest(t *testing.T, raw string) map[string]any {
	t.Helper()
	if raw == "" {
		return nil
	}
	choices, err := ResourceChoices(raw)
	if err != nil {
		t.Fatal(err)
	}
	return choices
}

func installResourceHistory(t *testing.T, port ChartLibrary, request ChartRequest, historical bool) {
	t.Helper()
	if !historical {
		if err := port.Apply(t.Context(), request); err != nil {
			t.Fatal(err)
		}
		return
	}
	// The released installer passed fully prepared defaults to Helm without
	// resource origins. Use the real native action to reproduce that history.
	prepared, resolved, err := preparedChart(request.Chart, request.Values, request.Namespace)
	if err != nil {
		t.Fatal(err)
	}
	delete(resolved, "resourceOrigins")
	install := action.NewInstall(port.config)
	install.ReleaseName, install.Namespace, install.Labels = "oberth", request.Namespace, revisionLabels(request)
	if _, err = install.RunWithContext(t.Context(), prepared, resolved); err != nil {
		t.Fatal(err)
	}
}

func nativeResourceUpgrade(t *testing.T, port ChartLibrary, target *chart.Chart) ChartRequest {
	t.Helper()
	history, err := port.Read(t.Context(), "oberth")
	if err != nil {
		t.Fatal(err)
	}
	choices, err := resolve(Choices{Context: "test", Namespace: "oberth", PipelineNamespace: "oberth-runs", URL: "https://ci.example"}, "ci.example")
	if err != nil {
		t.Fatal(err)
	}
	selected, err := values(Release{chart: target}, choices, history.Choices.Values)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := inputs(target, selected, "oberth")
	if err != nil {
		t.Fatal(err)
	}
	next := ChartRequest{Local: true, Chart: target, Namespace: "oberth", Values: resolved}
	next.bindHistory(history)
	return next
}

func resourceDefaultChart(t *testing.T, cpu string) *chart.Chart {
	t.Helper()
	ch, err := loader.Load("../../charts/oberth")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range ch.Raw {
		if file.Name != "values.yaml" {
			continue
		}
		var values map[string]any
		if err = yaml.Unmarshal(file.Data, &values); err != nil {
			t.Fatal(err)
		}
		values["resources"].(map[string]any)["requests"].(map[string]any)["cpu"] = cpu
		file.Data, err = yaml.Marshal(values)
		if err != nil {
			t.Fatal(err)
		}
	}
	files := make([]*loader.BufferedFile, 0, len(ch.Raw))
	for _, file := range ch.Raw {
		files = append(files, &loader.BufferedFile{Name: file.Name, Data: file.Data})
	}
	ch, err = loader.LoadFiles(files)
	if err != nil {
		t.Fatal(err)
	}
	return ch
}

func resourceDefaultPort() ChartLibrary {
	caps := chartutil.DefaultCapabilities.Copy()
	caps.KubeVersion = chartutil.KubeVersion{Version: "v1.30.0", Major: "1", Minor: "30"}
	return ChartLibrary{config: &action.Configuration{Releases: storage.Init(driver.NewMemory()), KubeClient: &kubefake.PrintingKubeClient{Out: io.Discard}, Capabilities: caps, Log: func(string, ...any) {}}}
}
