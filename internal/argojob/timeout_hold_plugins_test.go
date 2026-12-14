package argojob_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/publicerr"
	core "k8s.io/api/core/v1"
)

// Every parameterized archive location refuses before native selection.
func TestReviewParameterizedArchiveLocation(t *testing.T) {
	for _, field := range []string{"configuration", "key"} {
		for _, value := range []string{"", "nonempty"} {
			name := field + "-" + value
			if value == "" {
				name = field + "-empty"
			}
			t.Run(name, func(t *testing.T) {
				w := timingIsolationWorkflow("archive-plugin")
				w.Spec.Templates[0].Inputs.Artifacts = nil
				leaf := &w.Spec.Templates[0]
				w.Spec.Arguments.Parameters = append(w.Spec.Arguments.Parameters, wf.Parameter{Name: "archive-field", Value: wf.AnyStringPtr(value)})
				if field == "configuration" {
					leaf.ArchiveLocation.Plugin.Configuration = "{{workflow.parameters.archive-field}}"
				} else {
					leaf.ArchiveLocation.Plugin.Key = "{{workflow.parameters.archive-field}}"
				}
				_, err := tryPreparePodEvidenceWorkflow(t, "explicit", w)
				assertLocationRefusal(t, err, leaf.Name, "archive", "plugin."+field)
			})
		}
	}
}

// Defaults merge before arming and share the same literal-location rule.
func TestHoldPluginArchiveDefaults(t *testing.T) {
	for _, field := range []string{"configuration", "key"} {
		for _, value := range []string{"", "nonempty"} {
			name := field + "-" + value
			if value == "" {
				name = field + "-empty"
			}
			t.Run(name, func(t *testing.T) {
				w := timingIsolationWorkflow("archive-plugin")
				w.Spec.Templates[0].Inputs.Artifacts = nil
				leaf := &w.Spec.Templates[0]
				w.Spec.Arguments.Parameters = append(w.Spec.Arguments.Parameters, wf.Parameter{Name: "archive-field", Value: wf.AnyStringPtr(value)})
				expression := "{{workflow.parameters.archive-field}}"
				if field == "configuration" {
					leaf.ArchiveLocation.Plugin.Configuration = expression
				} else {
					leaf.ArchiveLocation.Plugin.Key = expression
				}
				w.Spec.TemplateDefaults = &wf.Template{ArchiveLocation: leaf.ArchiveLocation}
				leaf.ArchiveLocation = nil
				_, err := tryPreparePodEvidenceWorkflow(t, "explicit", w)
				assertLocationRefusal(t, err, leaf.Name, "archive", "plugin."+field)
			})
		}
	}
}

// A template can receive different values at each call. A default is not proof
// that the controller will select the same plugin for every invocation.
func TestHoldPluginInvocationFieldsRefuse(t *testing.T) {
	for _, scope := range []string{"archive", "output"} {
		for _, field := range []string{"configuration", "key"} {
			for _, parameter := range []string{"value", "default"} {
				t.Run(scope+"/"+field+"/"+parameter, func(t *testing.T) {
					checkHoldPluginInvocationFieldsRefuse(t, scope, field, parameter)
				})
			}
		}
	}
}

func invocationHoldPluginWorkflow(scope, field, parameter string) *wf.Workflow {
	w := timingIsolationWorkflow("archive-plugin")
	w.Spec.Templates[0].Inputs.Artifacts = nil
	leaf := &w.Spec.Templates[0]
	input := wf.Parameter{Name: "plugin-field"}
	if parameter == "default" {
		input.Default = wf.AnyStringPtr("nonempty")
	} else {
		input.Value = wf.AnyStringPtr("nonempty")
	}
	leaf.Inputs.Parameters = []wf.Parameter{input}
	plugin := leaf.ArchiveLocation.Plugin
	if scope == "output" {
		leaf.Outputs.Artifacts[0].Plugin = plugin
		leaf.ArchiveLocation = nil
	}
	if field == "configuration" {
		plugin.Configuration = "{{inputs.parameters.plugin-field}}"
	} else {
		plugin.Key = "{{inputs.parameters.plugin-field}}"
	}
	return w
}

func checkHoldPluginInvocationFieldsRefuse(t *testing.T, scope, field, parameter string) {
	t.Helper()
	w := invocationHoldPluginWorkflow(scope, field, parameter)
	leaf := &w.Spec.Templates[0]
	_, err := tryPreparePodEvidenceWorkflow(t, "explicit", w)
	want := "archiveLocation.plugin." + field
	if scope == "output" {
		want = "outputs.artifacts.plugin." + field
	}
	assertInvocationPluginRefusal(t, err, field, want)
	unarmed := preparePodEvidenceWorkflow(t, "unarmed", w).View()
	if unarmed.Plan.Entries[0].HoldArmed || !reflect.DeepEqual(unarmed.Workflow.Spec.Templates[0].ArchiveLocation, leaf.ArchiveLocation) || !reflect.DeepEqual(unarmed.Workflow.Spec.Templates[0].Outputs.Artifacts, leaf.Outputs.Artifacts) {
		t.Fatal("unarmed plugin locations changed")
	}
}

func assertInvocationPluginRefusal(t *testing.T, err error, field, want string) {
	t.Helper()
	artifact := "archive"
	if strings.HasPrefix(want, "outputs") {
		artifact = "outputs.result"
	}
	assertLocationRefusal(t, err, "build", artifact, "plugin."+field)
}

func assertLocationRefusal(t *testing.T, err error, names ...string) {
	t.Helper()
	var refusal *publicerr.Error
	if !errors.As(err, &refusal) || refusal.Code() != publicerr.InvalidInput {
		t.Fatalf("location expression must refuse at armed admission: %v", err)
	}
	if refusal.Reason() != "Hold needs literal artifact locations." || len(refusal.Reason()) > 40 || len(refusal.Remedy()) > 120 || strings.Contains(err.Error(), "nonempty") || strings.Contains(err.Error(), "{{") {
		t.Fatalf("refusal must be whole and bounded without its value: %v", err)
	}
	for _, name := range names {
		if !strings.Contains(err.Error(), name) {
			t.Fatalf("refusal must name template, artifact and field (%s): %v", name, err)
		}
	}
}

func captureHoldPluginPod(t *testing.T, name string, pod *core.Pod) {
	t.Helper()
	if out := os.Getenv("REVIEW_POD_OUTPUT"); out != "" {
		raw, err := json.MarshalIndent(pod, "", "  ")
		compositionOK(t, err)
		compositionOK(t, os.WriteFile(filepath.Join(out, name+".pod.json"), raw, 0600))
	}
}

func TestHoldPluginExpressionAdmissionRefuses(t *testing.T) {
	for _, field := range []string{"configuration", "key"} {
		t.Run(field, func(t *testing.T) {
			w := timingIsolationWorkflow("archive-plugin")
			w.Spec.Templates[0].Inputs.Artifacts = nil
			plugin := w.Spec.Templates[0].ArchiveLocation.Plugin
			if field == "configuration" {
				plugin.Configuration = "{{=sprig.toString(1)}}"
			} else {
				plugin.Key = "{{=sprig.toString(1)}}"
			}
			prepared, err := tryPreparePodEvidenceWorkflow(t, "explicit", w)
			if err == nil && !prepared.View().Plan.Entries[0].HoldArmed {
				t.Fatal("expression fixture did not reach armed admission")
			}
			assertLocationRefusal(t, err, w.Spec.Templates[0].Name, "archive", "plugin."+field)
			unarmed := preparePodEvidenceWorkflow(t, "unarmed", w).View()
			if unarmed.Plan.Entries[0].HoldArmed || !reflect.DeepEqual(unarmed.Workflow.Spec.Templates[0].ArchiveLocation, w.Spec.Templates[0].ArchiveLocation) {
				t.Fatal("unarmed plugin expressions changed")
			}
		})
	}
}

// A non-plugin location also participates in the native archive fallback.
func TestReviewParameterizedFallbackDependency(t *testing.T) {
	for _, value := range []string{"", "https://example.test/result"} {
		name := "empty"
		if value != "" {
			name = "nonempty"
		}
		t.Run(name, func(t *testing.T) {
			w := timingIsolationWorkflow("archive-incomplete-plugin")
			w.Spec.Templates[0].Inputs.Artifacts = nil
			w.Spec.Arguments.Parameters = append(w.Spec.Arguments.Parameters, wf.Parameter{Name: "output-url", Value: wf.AnyStringPtr(value)})
			for i := range w.Spec.Templates[0].Outputs.Artifacts {
				w.Spec.Templates[0].Outputs.Artifacts[i].ArtifactLocation = wf.ArtifactLocation{HTTP: &wf.HTTPArtifact{URL: "{{workflow.parameters.output-url}}"}}
			}
			_, err := tryPreparePodEvidenceWorkflow(t, "explicit", w)
			assertLocationRefusal(t, err, w.Spec.Templates[0].Name, "outputs.result", "http.url")
			unarmed := preparePodEvidenceWorkflow(t, "unarmed", w).View()
			if unarmed.Plan.Entries[0].HoldArmed || !reflect.DeepEqual(unarmed.Workflow.Spec.Templates[0].Outputs.Artifacts, w.Spec.Templates[0].Outputs.Artifacts) {
				t.Fatal("unarmed location expressions changed")
			}
		})
	}
}

func TestHoldIssuedSourceLocationArms(t *testing.T) {
	w := timingIsolationWorkflow("source")
	prepared := preparePodEvidenceWorkflow(t, "explicit", w).View()
	if !prepared.Plan.Entries[0].HoldArmed || !reflect.DeepEqual(prepared.Workflow.Spec.Templates[0].Inputs.Artifacts, w.Spec.Templates[0].Inputs.Artifacts) {
		t.Fatal("issued source must arm without changing its binding declaration")
	}
	pod := renderPreparedTimeoutPod(t, prepared)
	captureHoldPluginPod(t, "issued-source", pod)
	checkTimingIsolationPod(t, pod)
	unarmed := preparePodEvidenceWorkflow(t, "unarmed", w).View()
	if unarmed.Plan.Entries[0].HoldArmed || !reflect.DeepEqual(unarmed.Workflow.Spec.Templates[0].Inputs.Artifacts, w.Spec.Templates[0].Inputs.Artifacts) {
		t.Fatal("unarmed source declaration changed")
	}
}

func TestHoldLiteralLocationPods(t *testing.T) {
	t.Parallel()
	for _, shape := range []string{"archive", "output", "fallback", "input", "defaults"} {
		for _, value := range []string{"", "nonempty"} {
			t.Run(shape+"/"+value, func(t *testing.T) {
				t.Parallel()
				checkHoldLiteralLocationPod(t, shape, value)
			})
		}
	}
}

func checkHoldLiteralLocationPod(t *testing.T, shape, value string) {
	t.Helper()
	w := timingIsolationWorkflow("archive-plugin")
	leaf := &w.Spec.Templates[0]
	leaf.Inputs.Artifacts = nil
	switch shape {
	case "archive", "defaults":
		leaf.ArchiveLocation.Plugin.Configuration = value
		if shape == "defaults" {
			w.Spec.TemplateDefaults = &wf.Template{ArchiveLocation: leaf.ArchiveLocation}
			leaf.ArchiveLocation = nil
		}
	case "output":
		for i := range leaf.Outputs.Artifacts {
			leaf.Outputs.Artifacts[i].Plugin = &wf.PluginArtifact{Name: "oberth", Key: "result", Configuration: value}
		}
		leaf.ArchiveLocation = nil
	case "fallback":
		leaf.ArchiveLocation.Plugin.Configuration = ""
		for i := range leaf.Outputs.Artifacts {
			leaf.Outputs.Artifacts[i].HTTP = &wf.HTTPArtifact{URL: value}
		}
	case "input":
		leaf.Inputs.Artifacts = []wf.Artifact{{Name: "data", Path: "/inputs/data", ArtifactLocation: wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: value}}}}
	}
	prepared := preparePodEvidenceWorkflow(t, "explicit", w).View()
	pod := renderPreparedTimeoutPod(t, prepared)
	captureHoldPluginPod(t, "literal-"+shape+"-"+value, pod)
	if shape == "input" {
		checkLiteralInputTimingPod(t, pod)
	} else {
		checkTimingIsolationPod(t, pod)
	}
	if shape == "output" || shape == "input" || value != "" {
		assertTimingPlugin(t, pod)
	}
}

func TestHoldNonPluginLocationAdmissionRefuses(t *testing.T) {
	for _, shape := range []string{"input-raw", "output-s3", "archive-s3", "defaults-s3", "output-plugin-name"} {
		t.Run(shape, func(t *testing.T) { checkHoldLocationAdmissionRefusal(t, shape) })
	}
}

func checkHoldLocationAdmissionRefusal(t *testing.T, shape string) {
	t.Helper()
	w := deadlineHoldWorkflow("container", 60)
	leaf := &w.Spec.Templates[0]
	value := "{{workflow.parameters.private-value}}"
	w.Spec.Arguments.Parameters = []wf.Parameter{{Name: "private-value", Value: wf.AnyStringPtr("nonempty")}}
	location := wf.ArtifactLocation{S3: &wf.S3Artifact{S3Bucket: wf.S3Bucket{Bucket: value}, Key: "literal"}}
	artifact, field := "archive", "s3.bucket"
	switch shape {
	case "input-http", "input-raw":
		location = wf.ArtifactLocation{HTTP: &wf.HTTPArtifact{URL: value}}
		field = "http.url"
		if shape == "input-raw" {
			location = wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: value}}
			field = "raw.data"
		}
		artifact = "inputs.data"
		leaf.Inputs.Artifacts = []wf.Artifact{{Name: "data", Path: "/inputs/data", ArtifactLocation: location}}
	case "output-s3", "output-plugin-name":
		if shape == "output-plugin-name" {
			location = wf.ArtifactLocation{Plugin: &wf.PluginArtifact{Name: wf.ArtifactPluginName(value), Key: "result", Configuration: "{}"}}
			field = "plugin.name"
		}
		artifact = "outputs.result"
		leaf.Outputs.Artifacts = []wf.Artifact{{Name: "result", Path: "/tmp/result", ArtifactLocation: location}}
	case "archive-s3":
		leaf.ArchiveLocation = &location
	case "defaults-s3":
		w.Spec.TemplateDefaults = &wf.Template{ArchiveLocation: &location}
	}
	_, err := tryPreparePodEvidenceWorkflow(t, "explicit", w)
	assertLocationRefusal(t, err, "build", artifact, field)
	unarmed := preparePodEvidenceWorkflow(t, "unarmed", w).View()
	if unarmed.Plan.Entries[0].HoldArmed || !reflect.DeepEqual(unarmed.Workflow.Spec.Templates[0].Inputs, leaf.Inputs) || !reflect.DeepEqual(unarmed.Workflow.Spec.Templates[0].Outputs, leaf.Outputs) || !sameArchiveDefault(unarmed.Workflow, w) {
		t.Fatal("unarmed location fields changed")
	}
}

func sameArchiveDefault(a, b *wf.Workflow) bool {
	if b.Spec.TemplateDefaults == nil {
		return a.Spec.TemplateDefaults == nil
	}
	return a.Spec.TemplateDefaults != nil && reflect.DeepEqual(a.Spec.TemplateDefaults.ArchiveLocation, b.Spec.TemplateDefaults.ArchiveLocation)
}

func checkLiteralInputTimingPod(t *testing.T, pod *core.Pod) {
	t.Helper()
	found := false
	for _, c := range append(pod.Spec.Containers, pod.Spec.InitContainers...) {
		assertTimingMounts(t, c)
		if c.Name == "oberth-pod-evidence" {
			assertTimingProducer(t, c)
			found = true
		}
	}
	if !found {
		t.Fatal("literal input lacks the authenticated timing producer")
	}
	for _, c := range pod.Spec.Containers {
		path := "/oberth-hold-timing"
		if c.Name == "wait" || c.Name == "artifact-plugin-oberth" {
			path = "/mainctrfs" + path
		}
		assertTimingInput(t, c, path)
	}
}

func TestHoldIneligibleLocationAdmission(t *testing.T) {
	w := deadlineHoldWorkflow("container", 60)
	leaf := &w.Spec.Templates[0]
	leaf.Inputs.Artifacts = []wf.Artifact{{Name: "data", Path: "/inputs/data", ArtifactLocation: wf.ArtifactLocation{HTTP: &wf.HTTPArtifact{URL: "{{workflow.parameters.private-value}}"}}}}
	w.Spec.Arguments.Parameters = []wf.Parameter{{Name: "private-value", Value: wf.AnyStringPtr("nonempty")}}
	prepared := preparePodEvidenceWorkflow(t, "explicit", w).View()
	entry := prepared.Plan.Entries[0]
	if entry.HoldArmed || entry.HoldEligible || entry.HoldRefusal != "input data: origin unknown" || !reflect.DeepEqual(prepared.Workflow.Spec.Templates[0].Inputs, leaf.Inputs) {
		t.Fatal("ineligible template must bypass literal-only arming", entry)
	}
}

func TestHoldIssuedTokenFormsRefuse(t *testing.T) {
	for _, value := range []string{"prefix{{workflow.parameters.oberth-source}}", "{{workflow.parameters.oberth-source}}/suffix", "{{ workflow.parameters.oberth-source }}", "{{=workflow.parameters['oberth-source']}}", "{{workflow.parameters.oberth-source}}{{workflow.parameters.oberth-trigger}}", "{{inputs.parameters.field}}", "{{workflow.parameters.oberth-secretstore-address}}", "{{workflow.parameters.oberth-schedule}}", "{{workflow.parameters.oberth-future}}"} {
		t.Run(value, func(t *testing.T) {
			w := timingIsolationWorkflow("archive-plugin")
			w.Spec.Templates[0].ArchiveLocation.Plugin.Key = value
			if strings.HasPrefix(value, "{{inputs.") {
				w.Spec.Templates[0].Inputs.Parameters = []wf.Parameter{{Name: "field", Default: wf.AnyStringPtr("nonempty")}}
			}
			_, err := tryPreparePodEvidenceWorkflow(t, "explicit", w)
			assertLocationRefusal(t, err, "build", "archive", "plugin.key")
		})
	}
}
