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

// Exercise archive location fields resolved by the pinned controller.
func TestReviewParameterizedArchiveLocation(t *testing.T) {
	for _, field := range []string{"configuration", "key"} {
		for _, value := range []string{"", "nonempty"} {
			name := field + "-" + value
			if value == "" {
				name = field + "-empty"
			}
			t.Run(name, func(t *testing.T) {
				w := timingIsolationWorkflow("archive-plugin")
				leaf := &w.Spec.Templates[0]
				w.Spec.Arguments.Parameters = append(w.Spec.Arguments.Parameters, wf.Parameter{Name: "archive-field", Value: wf.AnyStringPtr(value)})
				if field == "configuration" {
					leaf.ArchiveLocation.Plugin.Configuration = "{{workflow.parameters.archive-field}}"
				} else {
					leaf.ArchiveLocation.Plugin.Key = "{{workflow.parameters.archive-field}}"
				}
				prepared := preparePodEvidenceWorkflow(t, "explicit", w).View()
				if !reflect.DeepEqual(prepared.Workflow.Spec.Templates[0].ArchiveLocation, leaf.ArchiveLocation) {
					t.Fatal("inventory substitution changed authored location")
				}
				pod := renderPreparedTimeoutPod(t, prepared)
				captureHoldPluginPod(t, "parameter-"+name, pod)
				if value != "" {
					assertTimingPlugin(t, pod)
				}
				checkTimingIsolationPod(t, pod)
			})
		}
	}
}

// Defaults are merged before arming, but their expressions must remain authored.
func TestHoldPluginArchiveDefaults(t *testing.T) {
	for _, field := range []string{"configuration", "key"} {
		for _, value := range []string{"", "nonempty"} {
			name := field + "-" + value
			if value == "" {
				name = field + "-empty"
			}
			t.Run(name, func(t *testing.T) {
				w := timingIsolationWorkflow("archive-plugin")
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
				prepared := preparePodEvidenceWorkflow(t, "explicit", w).View()
				if !reflect.DeepEqual(prepared.Workflow.Spec.Templates[0].ArchiveLocation, w.Spec.TemplateDefaults.ArchiveLocation) {
					t.Fatal("inventory substitution changed authored location", prepared.Plan)
				}
				pod := renderPreparedTimeoutPod(t, prepared)
				checkTimingIsolationPod(t, pod)
				if value != "" {
					assertTimingPlugin(t, pod)
				}
				captureHoldPluginPod(t, "defaults-"+name, pod)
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
	var refusal *publicerr.Error
	if !errors.As(err, &refusal) || refusal.Code() != publicerr.InvalidInput {
		t.Fatalf("invocation-dependent plugin must refuse at admission: %v", err)
	}
	if refusal.Reason() != "Unresolved plugin "+field+"." || !strings.Contains(refusal.Remedy(), want) || len(refusal.Reason()) > 40 || len(refusal.Remedy()) > 120 || strings.Contains(err.Error(), "nonempty") {
		t.Fatalf("refusal must name the field without printing its value: %v", err)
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
			var refusal *publicerr.Error
			if !errors.As(err, &refusal) || refusal.Reason() != "Unresolved plugin "+field+"." || !strings.Contains(refusal.Remedy(), "archiveLocation.plugin."+field) {
				t.Fatalf("plugin expressions must refuse at armed admission: %v", err)
			}
			unarmed := preparePodEvidenceWorkflow(t, "unarmed", w).View()
			if unarmed.Plan.Entries[0].HoldArmed || !reflect.DeepEqual(unarmed.Workflow.Spec.Templates[0].ArchiveLocation, w.Spec.Templates[0].ArchiveLocation) {
				t.Fatal("unarmed plugin expressions changed")
			}
		})
	}
}
