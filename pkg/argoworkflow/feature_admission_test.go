package argoworkflow

import (
	"encoding/json"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"strings"
	"testing"
)

func TestUnknownOberthFeaturesNameTheFeature(t *testing.T) {
	for _, config := range []string{`{"version":2,"kind":"main"}`, `{"version":1,"kind":"future"}`, `{"version":1,"kind":"main","future":true}`} {
		t.Run(config, func(t *testing.T) {
			w := simpleWorkflow()
			a := mainSource()
			a.Plugin.Configuration = config
			w.Spec.Templates[0].Inputs.Artifacts = append(w.Spec.Templates[0].Inputs.Artifacts, a)
			_, err := Prepare(t.Context(), requestFor(t, w), Policy{}, identityHooks())
			requireCode(t, err, "feature")
			if strings.Contains(config, `"kind":"future"`) && !strings.Contains(err.Error(), "kind future is unsupported") {
				t.Fatal("unsupported kind unnamed", err)
			}
			if strings.Contains(config, `"version":2`) && !strings.Contains(err.Error(), "version 2 is unsupported") {
				t.Fatal("unsupported version unnamed", err)
			}
			if !strings.Contains(err.Error(), "needs a newer server") || !strings.Contains(err.Error(), "configuration") {
				t.Fatal(err)
			}
		})
	}
}

func TestFeatureDiagnosisPreservesExactNativeAndSourceKeys(t *testing.T) {
	w := simpleWorkflow()
	raw, _ := json.Marshal(w)
	for _, pair := range [][2]string{{`"kind":"Workflow"`, `"Kind":"Workflow"`}, {`"entrypoint":"main"`, `"EntryPoint":"main"`}} {
		_, err := Decode([]byte(strings.Replace(string(raw), pair[0], pair[1], 1)))
		requireCode(t, err, "unknown_field")
		if strings.Contains(err.Error(), "newer server") {
			t.Fatal(err)
		}
	}
	a := mainSource()
	a.Plugin.Configuration = `{"version":1,"Kind":"main"}`
	w.Spec.Templates[0].Inputs.Artifacts = append(w.Spec.Templates[0].Inputs.Artifacts, a)
	_, err := Prepare(t.Context(), requestFor(t, w), Policy{}, identityHooks())
	requireCode(t, err, "source")
}

func TestUnknownOberthMetadataNamesFeature(t *testing.T) {
	for _, carrier := range []string{"workflow", "template", "pod", "defaults"} {
		t.Run(carrier, func(t *testing.T) {
			w := simpleWorkflow()
			annotations := map[string]string{"oberth.ci/future": "true"}
			switch carrier {
			case "workflow":
				w.Annotations = annotations
			case "template":
				w.Spec.Templates[0].Metadata.Annotations = annotations
			case "pod":
				w.Spec.PodMetadata = &wf.Metadata{Annotations: annotations}
			case "defaults":
				w.Spec.TemplateDefaults = &wf.Template{Metadata: wf.Metadata{Annotations: annotations}}
			}
			_, err := Prepare(t.Context(), requestFor(t, w), Policy{}, identityHooks())
			requireCode(t, err, "feature")
			findings := admissionFindings(t, err)
			for _, f := range findings {
				if f.Code != "feature" || f.Reason != "needs a newer server" ||
					f.Remedy != "Use a server that supports the named Oberth feature, or remove it." {
					t.Fatal("unknown feature diagnosis changed", findings)
				}
			}
			if !strings.Contains(err.Error(), "oberth.ci/future") {
				t.Fatal(err)
			}
		})
	}
}

func TestUnknownOberthNativeKeyNamesFeature(t *testing.T) {
	raw, _ := json.Marshal(simpleWorkflow())
	raw = []byte(strings.Replace(string(raw), `"entrypoint":"main"`, `"entrypoint":"main","oberthFutureFeature":true`, 1))
	_, err := Decode(raw)
	requireCode(t, err, "feature")
	if !strings.Contains(err.Error(), "spec.oberthFutureFeature") {
		t.Fatal(err)
	}
}
