package argojob_test

import (
	"encoding/json"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestHoldLiteralForwardedInputInventory(t *testing.T) {
	t.Parallel()
	for _, route := range []string{"dag", "steps", "nested", "inline"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			for _, declared := range []bool{false, true} {
				name := "forwarded"
				if declared {
					name = "declared-and-forwarded"
				}
				t.Run(name, func(t *testing.T) {
					t.Parallel()
					checkHoldForwardedInput(t, route, declared, name)
				})
			}
		})
	}
}

func forwardedHoldWorkflow(route string, declared bool) (*wf.Workflow, *wf.Template) {
	w := timingIsolationWorkflow("archive-incomplete-plugin")
	leaf := &w.Spec.Templates[0]
	leaf.Inputs.Artifacts = []wf.Artifact{{Name: "data", Path: "/inputs/data"}}
	if declared {
		leaf.Inputs.Artifacts[0].Raw = &wf.RawArtifact{Data: "local default"}
	}
	for i := range leaf.Outputs.Artifacts {
		leaf.Outputs.Artifacts[i].ArtifactLocation = wf.ArtifactLocation{HTTP: &wf.HTTPArtifact{URL: "https://example.test/result"}}
	}
	group := wf.Template{Name: "flow", Inputs: wf.Inputs{Artifacts: []wf.Artifact{{Name: "data", ArtifactLocation: wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: "forwarded literal"}}}}}, DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "build", Template: leaf.Name, Arguments: wf.Arguments{Artifacts: []wf.Artifact{{Name: "data", From: "{{inputs.artifacts.data}}"}}}}}}}
	w.Spec.Templates = append(w.Spec.Templates, group)
	w.Spec.Entrypoint = "flow"
	switch route {
	case "steps":
		w.Spec.Templates[1].DAG = nil
		w.Spec.Templates[1].Steps = []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{Name: "build", Template: leaf.Name, Arguments: group.DAG.Tasks[0].Arguments}}}}
	case "nested":
		middle := group.DeepCopy()
		middle.Name = "middle"
		middle.Inputs.Artifacts[0].ArtifactLocation = wf.ArtifactLocation{}
		w.Spec.Templates = append(w.Spec.Templates, *middle)
		w.Spec.Templates[1].DAG.Tasks[0].Template = "middle"
	case "inline":
		inline := leaf.DeepCopy()
		w.Spec.Templates[1].DAG.Tasks[0].Template = ""
		w.Spec.Templates[1].DAG.Tasks[0].Inline = inline
		w.Spec.Templates = w.Spec.Templates[1:]
	}
	return w, leaf
}

func checkHoldForwardedInput(t *testing.T, route string, declared bool, name string) {
	t.Helper()
	w, leaf := forwardedHoldWorkflow(route, declared)
	prepared := preparePodEvidenceWorkflow(t, "explicit", w).View()
	if !prepared.Plan.Entries[0].HoldArmed {
		t.Fatal("forwarded input did not arm", prepared.Plan)
	}
	admitted := &prepared.Workflow.Spec.Templates[0]
	if route == "inline" {
		admitted = prepared.Workflow.Spec.Templates[0].DAG.Tasks[0].Inline
	}
	if !reflect.DeepEqual(admitted.Inputs.Artifacts, leaf.Inputs.Artifacts) {
		t.Fatal("forwarding changed authored input declaration")
	}
	name = route + "-" + name
	if out := os.Getenv("REVIEW_POD_OUTPUT"); out != "" {
		raw, err := json.MarshalIndent(prepared.Workflow, "", "  ")
		compositionOK(t, err)
		compositionOK(t, os.WriteFile(filepath.Join(out, name+".workflow.json"), raw, 0600))
	}
	if got := holdCommandDeadline(*admitted); got != "60" {
		t.Fatal("native extension changed command budget", got)
	}
	pod := renderShippedHoldPod(t, prepared.Workflow)
	captureHoldPluginPod(t, name, pod)
	checkLiteralInputTimingPod(t, pod)
	assertTimingPlugin(t, pod)
}

func TestHoldRuntimeOutputLocationRefuses(t *testing.T) {
	w := timingIsolationWorkflow("archive-incomplete-plugin")
	leaf := &w.Spec.Templates[0]
	leaf.Inputs.Artifacts = []wf.Artifact{{Name: "data", Path: "/inputs/data"}}
	for i := range leaf.Outputs.Artifacts {
		leaf.Outputs.Artifacts[i].ArtifactLocation = wf.ArtifactLocation{HTTP: &wf.HTTPArtifact{URL: "https://example.test/result"}}
	}
	producer := wf.Template{Name: "producer", Container: leaf.Container.DeepCopy(), Outputs: wf.Outputs{Artifacts: []wf.Artifact{{Name: "data", Path: "/tmp/output", ArtifactLocation: wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: "private-output-value"}}}}}}
	group := wf.Template{Name: "flow", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "produce", Template: "producer"}, {Name: "build", Template: leaf.Name, Dependencies: []string{"produce"}, Arguments: wf.Arguments{Artifacts: []wf.Artifact{{Name: "data", From: "{{tasks.produce.outputs.artifacts.data}}"}}}}}}}
	w.Spec.Templates = append(w.Spec.Templates, producer, group)
	w.Spec.Entrypoint = "flow"
	_, err := tryPreparePodEvidenceWorkflow(t, "explicit", w)
	if err == nil || !strings.Contains(err.Error(), "Hold input location is unresolved.") || !strings.Contains(err.Error(), "build") || !strings.Contains(err.Error(), "data") || strings.Contains(err.Error(), "private-output-value") {
		t.Fatal("unknown native invocation inventory did not refuse by name", err)
	}
	unarmed := preparePodEvidenceWorkflow(t, "unarmed", w).View()
	if !reflect.DeepEqual(unarmed.Workflow.Spec.Templates[0].Inputs, leaf.Inputs) {
		t.Fatal("unarmed invocation declaration changed")
	}
}

func TestHoldForwardedLocationTokens(t *testing.T) {
	for _, value := range []string{"", "literal"} {
		w, _ := forwardedHoldWorkflow("dag", true)
		w.Spec.Arguments.Parameters = []wf.Parameter{{Name: "authored", Value: wf.AnyStringPtr(value)}}
		w.Spec.Templates[1].Inputs.Artifacts[0].Raw.Data = "{{workflow.parameters.authored}}"
		_, err := tryPreparePodEvidenceWorkflow(t, "explicit", w)
		assertLocationRefusal(t, err, "build", "inputs.data", "raw.data")
	}
	w, _ := forwardedHoldWorkflow("dag", true)
	w.Spec.Templates[1].Inputs.Artifacts[0].Raw.Data = "{{workflow.parameters.oberth-trigger}}"
	prepared := preparePodEvidenceWorkflow(t, "explicit", w).View()
	if !prepared.Plan.Entries[0].HoldArmed || prepared.Workflow.Spec.Templates[1].Inputs.Artifacts[0].Raw.Data != "{{workflow.parameters.oberth-trigger}}" {
		t.Fatal("issued forwarding lost arming or authored token")
	}
}
