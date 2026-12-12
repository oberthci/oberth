package argojob

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestHoldLiteralLocationFields(t *testing.T) {
	for _, scope := range []string{"archive", "inputs", "outputs"} {
		for _, shape := range []string{
			`{"plugin":{"name":"VALUE"}}`, `{"plugin":{"configuration":"VALUE"}}`, `{"plugin":{"key":"VALUE"}}`,
			`{"http":{"url":"VALUE"}}`, `{"http":{"headers":[{"name":"x","value":"VALUE"}]}}`,
			`{"s3":{"bucket":"VALUE"}}`, `{"s3":{"key":"VALUE"}}`, `{"s3":{"endpoint":"VALUE"}}`,
			`{"s3":{"accessKeySecret":{"name":"VALUE","key":"k"}}}`,
			`{"git":{"repo":"VALUE"}}`, `{"git":{"revision":"VALUE"}}`,
			`{"artifactory":{"url":"VALUE"}}`, `{"azure":{"container":"VALUE"}}`, `{"azure":{"blob":"VALUE"}}`,
			`{"hdfs":{"addresses":["VALUE"]}}`, `{"hdfs":{"path":"VALUE"}}`,
			`{"raw":{"data":"VALUE"}}`, `{"oss":{"bucket":"VALUE"}}`, `{"oss":{"key":"VALUE"}}`,
			`{"gcs":{"bucket":"VALUE"}}`, `{"gcs":{"key":"VALUE"}}`,
		} {
			t.Run(scope+"/"+shape, func(t *testing.T) { checkHoldLiteralLocation(t, scope, shape) })
		}
	}
}

func checkHoldLiteralLocation(t *testing.T, scope, shape string) {
	t.Helper()
	for _, value := range []string{"literal", "{{workflow.parameters.private-value}}", "{{=sprig.toString(1)}}", "prefix{{inputs.parameters.x}}"} {
		var location wf.ArtifactLocation
		if err := json.Unmarshal([]byte(strings.ReplaceAll(shape, "VALUE", value)), &location); err != nil {
			t.Fatal(err)
		}
		leaf := &wf.Template{Name: "build"}
		switch scope {
		case "archive":
			leaf.ArchiveLocation = &location
		case "inputs":
			leaf.Inputs.Artifacts = []wf.Artifact{{Name: "data", ArtifactLocation: location}}
		case "outputs":
			leaf.Outputs.Artifacts = []wf.Artifact{{Name: "data", ArtifactLocation: location}}
		}
		before := leaf.DeepCopy()
		_, err := holdLiteralLocations(t.Context(), nativeLeaf{template: leaf})
		if !reflect.DeepEqual(before, leaf) {
			t.Fatal("literal guard changed authored fields")
		}
		if value == "literal" {
			if err != nil {
				t.Fatal("literal field refused", err)
			}
			continue
		}
		checkLiteralLocationRefusal(t, err, scope, value)
	}
}

func TestHoldLiteralLocationScope(t *testing.T) {
	leaf := &wf.Template{Name: "build", Inputs: wf.Inputs{Parameters: []wf.Parameter{{Name: "x", Value: wf.AnyStringPtr("{{workflow.name}}")}}}, Outputs: wf.Outputs{Artifacts: []wf.Artifact{{Name: "result", Path: "{{inputs.parameters.path}}", ArtifactLocation: wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: "literal"}}}}}}
	before := leaf.DeepCopy()
	if _, err := holdLiteralLocations(t.Context(), nativeLeaf{template: leaf}); err != nil || !reflect.DeepEqual(before, leaf) {
		t.Fatal("guard changed or evaluated fields outside locations", err)
	}
}

func checkLiteralLocationRefusal(t *testing.T, err error, scope, value string) {
	t.Helper()
	var refusal *publicerr.Error
	if !errors.As(err, &refusal) || refusal.Code() != publicerr.InvalidInput || !strings.Contains(err.Error(), "build") || !strings.Contains(err.Error(), scope) || strings.Contains(err.Error(), value) {
		t.Fatalf("location expression needs a named refusal without its value: %v", err)
	}
}

func TestHoldIssuedLocationInventory(t *testing.T) {
	for _, scope := range []string{"archive", "inputs", "outputs"} {
		for _, shape := range []string{`{"plugin":{"name":"oberth","key":"VALUE","configuration":"{}"}}`, `{"plugin":{"name":"oberth","key":"result","configuration":"VALUE"}}`, `{"http":{"url":"VALUE","headers":[{"name":"x","value":"VALUE"}]}}`, `{"hdfs":{"addresses":["VALUE"]}}`, `{"git":{"repo":"VALUE","depth":18446744073709551615}}`} {
			t.Run(scope+"/"+shape, func(t *testing.T) { checkHoldIssuedLocationInventory(t, scope, shape) })
		}
	}
}

func checkHoldIssuedLocationInventory(t *testing.T, scope, shape string) {
	t.Helper()
	token := "{{workflow.parameters.oberth-source}}"
	var location wf.ArtifactLocation
	if err := json.Unmarshal([]byte(strings.ReplaceAll(shape, "VALUE", token)), &location); err != nil {
		t.Fatal(err)
	}
	template := &wf.Template{Name: "build"}
	switch scope {
	case "archive":
		template.ArchiveLocation = &location
	case "inputs":
		template.Inputs.Artifacts = []wf.Artifact{{Name: "data", ArtifactLocation: location}}
	case "outputs":
		template.Outputs.Artifacts = []wf.Artifact{{Name: "data", ArtifactLocation: location}}
	}
	before := template.DeepCopy()
	inventory, err := holdLiteralLocations(t.Context(), nativeLeaf{template: template, issued: map[string]string{token: "issued-literal"}})
	if err != nil {
		t.Fatal("issued literal refused", err)
	}
	want := strings.ReplaceAll(shape, "VALUE", "issued-literal")
	var expected wf.ArtifactLocation
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatal(err)
	}
	got := inventory.ArchiveLocation
	if scope == "inputs" {
		got = &inventory.Inputs.Artifacts[0].ArtifactLocation
	}
	if scope == "outputs" {
		got = &inventory.Outputs.Artifacts[0].ArtifactLocation
	}
	if !reflect.DeepEqual(got, &expected) || !reflect.DeepEqual(before, template) {
		t.Fatal("inventory did not receive only the issued literal, or changed authored location")
	}
	_, err = holdLiteralLocations(t.Context(), nativeLeaf{template: template})
	checkLiteralLocationRefusal(t, err, scope, token)
}

func TestHoldEffectiveInputInventoryRefusesUnknown(t *testing.T) {
	for _, locations := range [][]*wf.ArtifactLocation{nil, {nil}, {{}, {Raw: &wf.RawArtifact{Data: "authored-private-value"}}}} {
		leaf := &wf.Template{Name: "build", Inputs: wf.Inputs{Artifacts: []wf.Artifact{{Name: "data", ArtifactLocation: wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: "authored-default"}}}}}}
		leaf.ArchiveLocation = &wf.ArtifactLocation{Plugin: &wf.PluginArtifact{Name: "oberth"}}
		leaf.Outputs.Artifacts = []wf.Artifact{{Name: "result", ArtifactLocation: wf.ArtifactLocation{HTTP: &wf.HTTPArtifact{URL: "https://example.test/result"}}}}
		_, err := holdLiteralLocations(t.Context(), nativeLeaf{template: leaf, inputs: map[string][]*wf.ArtifactLocation{"data": locations}})
		var refusal *publicerr.Error
		if !errors.As(err, &refusal) || refusal.Code() != publicerr.InvalidInput || refusal.Reason() != "Hold input location is unresolved." || len(refusal.Reason()) > 40 || len(refusal.Remedy()) > 120 || !strings.Contains(err.Error(), "build") || !strings.Contains(err.Error(), "data") || strings.Contains(err.Error(), "authored-private-value") {
			t.Fatal("unknown inventory needs a short named refusal", err)
		}
	}
}

func TestHoldEffectiveInputLocationsPreserveDeclarations(t *testing.T) {
	leaf := &wf.Template{Name: "build", Inputs: wf.Inputs{Artifacts: []wf.Artifact{{Name: "data", ArtifactLocation: wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: "default"}}}}}}
	before := leaf.DeepCopy()
	issued := map[string]string{"{{workflow.parameters.oberth-source}}": "issued"}
	for _, value := range []string{"literal", "{{workflow.parameters.oberth-source}}", "{{workflow.parameters.authored}}"} {
		inputs := map[string][]*wf.ArtifactLocation{"data": {{Raw: &wf.RawArtifact{Data: value}}}}
		inventory, err := holdLiteralLocations(t.Context(), nativeLeaf{template: leaf, inputs: inputs, issued: issued})
		if value == "{{workflow.parameters.authored}}" {
			checkLiteralLocationRefusal(t, err, "inputs", value)
			continue
		}
		want := value
		if value == "{{workflow.parameters.oberth-source}}" {
			want = "issued"
		}
		if err != nil || inventory.Inputs.Artifacts[0].Raw.Data != want || !reflect.DeepEqual(before, leaf) || inputs["data"][0].Raw.Data != value {
			t.Fatal("effective location did not stay detached", err)
		}
	}
}

func TestHoldUnknownInputInventoryStablePlugins(t *testing.T) {
	for _, kind := range []string{"no-archive-plugin", "complete-archive", "archive-logs", "explicit-output-plugin"} {
		t.Run(kind, func(t *testing.T) {
			template := &wf.Template{Name: "build", Inputs: wf.Inputs{Artifacts: []wf.Artifact{{Name: "data"}}}, Outputs: wf.Outputs{Artifacts: []wf.Artifact{{Name: "result", ArtifactLocation: wf.ArtifactLocation{HTTP: &wf.HTTPArtifact{URL: "https://example.test/result"}}}}}, ArchiveLocation: &wf.ArtifactLocation{Plugin: &wf.PluginArtifact{Name: "oberth"}}}
			switch kind {
			case "no-archive-plugin":
				template.ArchiveLocation = nil
			case "complete-archive":
				template.ArchiveLocation.Plugin.Configuration = "{}"
				template.ArchiveLocation.Plugin.Key = "literal"
			case "archive-logs":
				template.ArchiveLocation.ArchiveLogs = new(true)
			case "explicit-output-plugin":
				template.Outputs.Artifacts[0].ArtifactLocation = wf.ArtifactLocation{Plugin: &wf.PluginArtifact{Name: "oberth", Configuration: "{}", Key: "literal"}}
			}
			if _, err := holdLiteralLocations(t.Context(), nativeLeaf{template: template, inputs: map[string][]*wf.ArtifactLocation{"data": {nil}}}); err != nil {
				t.Fatal("input-independent plugin inventory was refused", err)
			}
		})
	}
}
