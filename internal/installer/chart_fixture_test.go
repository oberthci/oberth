package installer_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/yaml"
)

//nolint:gochecknoglobals // A process owns one immutable archive; each load returns private chart state.
var installerChartFixture struct {
	sync.Once
	directory, path string
	err             error
}

// Keep the full chart, templates and admission schemas. Repeated engine tests
// need no indentation-heavy schema copies in every native revision.
// Direct chart tests continue to render the original pinned dependencies.
func fixtureChartPath(t *testing.T) string {
	t.Helper()
	installerChartFixture.Do(func() {
		installerChartFixture.directory, installerChartFixture.err = os.MkdirTemp(os.Getenv("GOTMPDIR"), "installer-chart-")
		if installerChartFixture.err != nil {
			return
		}
		installerChartFixture.path, installerChartFixture.err = buildInstallerChart(installerChartFixture.directory)
	})
	if installerChartFixture.err != nil {
		t.Fatal(installerChartFixture.err)
	}
	return installerChartFixture.path
}

func buildInstallerChart(directory string) (string, error) {
	ch, err := loader.Load(chartPath())
	if err != nil {
		return "", err
	}
	for _, dependency := range ch.Dependencies() {
		for _, file := range dependency.Files {
			if !strings.HasPrefix(file.Name, "files/crds/minimal/") {
				continue
			}
			var object map[string]any
			if err = yaml.Unmarshal(file.Data, &object); err != nil {
				return "", err
			}
			file.Data, err = compactDefinition(object)
			if err != nil {
				return "", err
			}
		}
	}
	return chartutil.Save(ch, directory)
}

// Keep YAML metadata for the native template's resource-policy substitution,
// and encode each unchanged OpenAPI schema as one compact JSON flow value.
func compactDefinition(object map[string]any) ([]byte, error) {
	spec := object["spec"].(map[string]any)
	var schemas [][]byte
	for i, version := range spec["versions"].([]any) {
		schema, _ := version.(map[string]any)["schema"].(map[string]any)
		raw, err := json.Marshal(schema["openAPIV3Schema"])
		if err != nil {
			return nil, err
		}
		schemas = append(schemas, raw)
		schema["openAPIV3Schema"] = fmt.Sprintf("schema-flow-%d", i)
	}
	raw, err := yaml.Marshal(object)
	if err != nil {
		return nil, err
	}
	for i, schema := range schemas {
		placeholder := fmt.Appendf(nil, "openAPIV3Schema: schema-flow-%d", i)
		raw = bytes.ReplaceAll(raw, placeholder, append([]byte("openAPIV3Schema: "), schema...))
	}
	return raw, nil
}

func TestInstallerFixturePreservesRenderedContract(t *testing.T) {
	for _, values := range []map[string]any{nil,
		{"pipeline": map[string]any{"namespace": "runs"}, "runs": map[string]any{"parallel": 0}},
		{"argoNative": map[string]any{"crds": map[string]any{"keep": false}}},
		{"sharedWorkflowDefinitions": []any{"workflows.argoproj.io", "workflowtasksets.argoproj.io"}},
		{"secretStore": map[string]any{"bundled": false, "address": "https://external.oberth.svc"}},
	} {
		t.Run(fmt.Sprint(values), func(t *testing.T) {
			want := renderedIn(t, values, "frontdoor")
			ch, err := loader.Load(fixtureChartPath(t))
			if err != nil {
				t.Fatal(err)
			}
			files, err := installer.Render(ch, values, "frontdoor")
			if err != nil {
				t.Fatal(err)
			}
			got := chartObjects(t, files)
			normalize := func(objects []map[string]any) map[string]map[string]any {
				result := map[string]map[string]any{}
				for _, object := range objects {
					metadata := object["metadata"].(map[string]any)
					result[fmt.Sprint(object["kind"], "/", metadata["namespace"], "/", metadata["name"])] = object
				}
				return result
			}
			if len(want) != len(got) || !reflect.DeepEqual(normalize(want), normalize(got)) {
				t.Fatal("compact fixture changed rendered resources")
			}
		})
	}
}

//nolint:gochecknoglobals // Only private deep copies leave this immutable rendered fixture cache.
var defaultChartFixtures struct {
	sync.Mutex
	objects map[string][]map[string]any
}

func defaultChartObjects(t *testing.T, namespace string) []map[string]any {
	t.Helper()
	defaultChartFixtures.Lock()
	defer defaultChartFixtures.Unlock()
	if defaultChartFixtures.objects == nil {
		defaultChartFixtures.objects = map[string][]map[string]any{}
	}
	objects, ok := defaultChartFixtures.objects[namespace]
	if !ok {
		objects = renderChartObjects(t, nil, namespace)
		defaultChartFixtures.objects[namespace] = objects
	}
	result := make([]map[string]any, len(objects))
	for i, object := range objects {
		result[i] = runtime.DeepCopyJSON(object)
	}
	return result
}

func TestDefaultChartFixtureHasPrivateObjects(t *testing.T) {
	first := rendered(t, nil)
	second := rendered(t, nil)
	first[0]["metadata"].(map[string]any)["name"] = "changed-fixture"
	if !reflect.DeepEqual(second, rendered(t, nil)) {
		t.Fatal("a test mutated another test's rendered defaults")
	}
}
