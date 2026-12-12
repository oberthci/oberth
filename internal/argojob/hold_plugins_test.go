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
		err := holdLiteralLocations(nativeLeaf{template: leaf})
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
	if err := holdLiteralLocations(nativeLeaf{template: leaf}); err != nil || !reflect.DeepEqual(before, leaf) {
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
