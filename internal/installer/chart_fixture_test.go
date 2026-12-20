package installer_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/yaml"
)

//nolint:gochecknoglobals // Render reloads Raw before Helm mutates chart inputs.
var renderChartFixture = sync.OnceValues(func() (*chart.Chart, error) {
	return loader.Load(chartPath())
})

func chartForRender(t *testing.T) *chart.Chart {
	t.Helper()
	ch, err := renderChartFixture()
	if err != nil {
		t.Fatal(err)
	}
	return ch
}

//nolint:gochecknoglobals // A process owns one immutable archive; each load returns private chart state.
var installerChartFixture struct {
	sync.Once
	directory, path string
	release         installer.Release
	err             error
}

// Keep the chart templates and all admission schemas checked by the engine.
// Native-controller-only kinds need only definition identity in engine/history
// fixtures. The guard below rejects trimming any kind
// with a product submission payload. Direct chart tests keep the pinned chart.
func fixtureChartPath(t *testing.T) string {
	t.Helper()
	installerChartFixture.Do(func() {
		installerChartFixture.directory, installerChartFixture.err = os.MkdirTemp(os.Getenv("GOTMPDIR"), "installer-chart-")
		if installerChartFixture.err != nil {
			return
		}
		installerChartFixture.path, installerChartFixture.err = buildInstallerChart(installerChartFixture.directory)
		if installerChartFixture.err == nil {
			installerChartFixture.release, installerChartFixture.err = installer.LocalRelease(installerChartFixture.path)
		}
	})
	if installerChartFixture.err != nil {
		t.Fatal(installerChartFixture.err)
	}
	return installerChartFixture.path
}

func localFixtureRelease(t *testing.T) installer.Release {
	t.Helper()
	fixtureChartPath(t)
	return installer.CopyReleaseForTest(t, installerChartFixture.release)
}

func buildInstallerChart(directory string) (string, error) {
	ch, err := loader.Load(chartPath())
	if err != nil {
		return "", err
	}
	for _, dependency := range ch.Dependencies() {
		dependency.Files = slices.DeleteFunc(dependency.Files, func(file *chart.File) bool {
			return strings.HasSuffix(file.Name, ".md") || strings.HasPrefix(file.Name, "tests/")
		})
		for _, file := range dependency.Files {
			if !strings.HasPrefix(file.Name, "files/crds/minimal/") {
				continue
			}
			file.Data, err = fixtureDefinition(file.Data)
			if err != nil {
				return "", err
			}
		}
	}
	return chartutil.Save(ch, directory)
}

func nativeFixtureKind(kind string) bool {
	switch kind {
	case "WorkflowTaskSet", "WorkflowEventBinding", "WorkflowArtifactGCTask", "WorkflowTemplate", "ClusterWorkflowTemplate":
		return true
	default:
		return false
	}
}

func fixtureDefinition(data []byte) ([]byte, error) {
	var object map[string]any
	if err := yaml.Unmarshal(data, &object); err != nil {
		return nil, err
	}
	spec := object["spec"].(map[string]any)
	kind := spec["names"].(map[string]any)["kind"].(string)
	if nativeFixtureKind(kind) {
		if installer.DefinitionHasPayloadForTest(kind) {
			return nil, fmt.Errorf("submitted %s payload requires its full fixture schema", kind)
		}
		for _, version := range spec["versions"].([]any) {
			version.(map[string]any)["schema"] = map[string]any{"openAPIV3Schema": map[string]any{
				"type": "object", "x-kubernetes-preserve-unknown-fields": true,
			}}
		}
	}
	return compactDefinition(object)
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
	t.Parallel()
	for _, values := range []map[string]any{nil,
		{"pipeline": map[string]any{"namespace": "runs"}, "runs": map[string]any{"parallel": 0}},
		{"argoNative": map[string]any{"crds": map[string]any{"keep": false}}},
		{"sharedWorkflowDefinitions": []any{"workflows.argoproj.io", "workflowtasksets.argoproj.io"}},
		{"secretStore": map[string]any{"bundled": false, "address": "https://external.oberth.svc"}},
	} {
		t.Run(fmt.Sprint(values), func(t *testing.T) {
			t.Parallel()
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

			if len(want) != len(got) || !reflect.DeepEqual(fixtureResources(t, want, false), fixtureResources(t, got, true)) {
				t.Fatal("compact fixture changed rendered resources")
			}
		})
	}
}

func fixtureResources(t *testing.T, objects []map[string]any, fixture bool) map[string]map[string]any {
	t.Helper()
	result := map[string]map[string]any{}
	for _, object := range objects {
		metadata := object["metadata"].(map[string]any)
		if object["kind"] == "CustomResourceDefinition" && nativeFixtureKind(object["spec"].(map[string]any)["names"].(map[string]any)["kind"].(string)) {
			for _, version := range object["spec"].(map[string]any)["versions"].([]any) {
				schema := version.(map[string]any)["schema"].(map[string]any)
				if fixture && !reflect.DeepEqual(schema["openAPIV3Schema"], map[string]any{
					"type": "object", "x-kubernetes-preserve-unknown-fields": true,
				}) {
					t.Fatal("native-only fixture schema differs from its declared minimum")
				}
				delete(schema, "openAPIV3Schema")
			}
		}
		result[fmt.Sprint(object["kind"], "/", metadata["namespace"], "/", metadata["name"])] = object
	}
	return result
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
	return copyRenderedObjects(objects)
}

//nolint:gochecknoglobals // Keys are the exact rendered definition documents; callers receive private copies.
var renderedDefinitions = struct {
	sync.Mutex
	objects map[string][]map[string]any
}{objects: make(map[string][]map[string]any)}

func copiedChartDefinitions(t *testing.T, name, raw string) []map[string]any {
	t.Helper()
	renderedDefinitions.Lock()
	defer renderedDefinitions.Unlock()
	objects, ok := renderedDefinitions.objects[raw]
	if !ok {
		objects = decodeChartObjects(t, name, raw)
		renderedDefinitions.objects[raw] = objects
	}
	return copyRenderedObjects(objects)
}

func copyRenderedObjects(objects []map[string]any) []map[string]any {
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
	changed := installer.ReleaseChartForTest(localFixtureRelease(t))
	version, schema := changed.Metadata.AppVersion, changed.Values["targetSchema"]
	raw := bytes.Clone(changed.Raw[0].Data)
	changed.Metadata.AppVersion = "another-fixture"
	changed.Values["targetSchema"] = -1
	changed.Raw[0].Data[0] ^= 1
	other := installer.ReleaseChartForTest(localFixtureRelease(t))
	if other.Metadata.AppVersion != version || other.Values["targetSchema"] != schema || !bytes.Equal(other.Raw[0].Data, raw) {
		t.Fatal("a test mutated the shared chart input")
	}
}
