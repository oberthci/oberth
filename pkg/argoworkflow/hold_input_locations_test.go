package argoworkflow

import (
	"reflect"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/workflow/common"
	"github.com/oberthci/oberth/internal/admissioncontract"
	core "k8s.io/api/core/v1"
)

func TestHoldInputLocationsNativeReplacement(t *testing.T) {
	for _, supplied := range []bool{false, true} {
		t.Run(map[bool]string{false: "default", true: "argument"}[supplied], func(t *testing.T) {
			w := simpleWorkflow()
			leaf := &w.Spec.Templates[0]
			leaf.Inputs.Artifacts = []wf.Artifact{{Name: "data", Path: "/inputs/data", ArtifactLocation: wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: "default"}}}}
			args := wf.Arguments{}
			if supplied {
				args.Artifacts = []wf.Artifact{{Name: "data", ArtifactLocation: wf.ArtifactLocation{HTTP: &wf.HTTPArtifact{URL: "https://example.test/argument"}}}}
			}
			w.Spec.Templates = append(w.Spec.Templates, wf.Template{Name: "flow", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "work", Template: leaf.Name, Arguments: args}}}})
			w.Spec.Entrypoint = "flow"
			before := w.DeepCopy()
			g := newGraph(t.Context(), w, admissioncontract.PrepareRequest{}, Policy{})
			g.build()
			g.inventory = g.sources()
			got := g.holdInputLocations()[leaf.Name]["data"]
			native, err := common.ProcessArgs(t.Context(), leaf, &args, nil, nil, true, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || !reflect.DeepEqual(got[0], &native.Inputs.Artifacts[0].ArtifactLocation) {
				t.Fatal("inventory differs from native replacement", got, native)
			}
			if !reflect.DeepEqual(before, w) {
				t.Fatal("inventory changed authored workflow")
			}
		})
	}
}

func TestHoldInputLocationsCallRoutes(t *testing.T) {
	for _, route := range []string{"dag", "steps", "inline", "dag-hook", "step-hook", "workflow-hook", "dynamic", "template-default"} {
		t.Run(route, func(t *testing.T) {
			checkHoldInputLocationRoute(t, route)
		})
	}
}

func checkHoldInputLocationRoute(t *testing.T, route string) {
	t.Helper()
	leaf := wf.Template{Name: "leaf", Container: &core.Container{}, Inputs: wf.Inputs{Artifacts: []wf.Artifact{{Name: "data"}}}}
	args := wf.Arguments{Artifacts: []wf.Artifact{{Name: "data", From: "{{inputs.artifacts.data}}"}}}
	call := wf.DAGTask{Name: "work", Template: "leaf", Arguments: args}
	group := wf.Template{Name: "flow", Inputs: wf.Inputs{Artifacts: []wf.Artifact{{Name: "data", ArtifactLocation: wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: "forwarded"}}}}}, DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{call}}}
	w := &wf.Workflow{Spec: wf.WorkflowSpec{Entrypoint: "flow", Templates: []wf.Template{leaf, group}}}
	switch route {
	case "steps", "step-hook":
		w.Spec.Templates[1].DAG = nil
		step := wf.WorkflowStep{Name: "work", Template: "leaf", Arguments: args}
		if route == "step-hook" {
			step.Arguments = wf.Arguments{}
			step.Hooks = wf.LifecycleHooks{"running": {Template: "leaf", Arguments: args}}
		}
		w.Spec.Templates[1].Steps = []wf.ParallelSteps{{Steps: []wf.WorkflowStep{step}}}
	case "inline":
		w.Spec.Templates[1].DAG.Tasks[0].Template = ""
		w.Spec.Templates[1].DAG.Tasks[0].Inline = leaf.DeepCopy()
	case "dag-hook":
		w.Spec.Templates[1].DAG.Tasks[0].Arguments = wf.Arguments{}
		w.Spec.Templates[1].DAG.Tasks[0].Hooks = wf.LifecycleHooks{"running": {Template: "leaf", Arguments: args}}
	case "workflow-hook":
		w.Spec.Hooks = wf.LifecycleHooks{"exit": {Template: "leaf", Arguments: wf.Arguments{Artifacts: []wf.Artifact{{Name: "data", ArtifactLocation: group.Inputs.Artifacts[0].ArtifactLocation}}}}}
	case "dynamic":
		w.Spec.Templates[1].DAG.Tasks[0].Template = "{{inputs.parameters.target}}"
	case "template-default":
		w.Spec.TemplateDefaults = &wf.Template{Inputs: group.Inputs}
		w.Spec.Templates[1].Inputs = wf.Inputs{}
	}
	g := newGraph(t.Context(), w, admissioncontract.PrepareRequest{}, Policy{})
	g.build()
	g.inventory = g.sources()
	inv := g.holdInputLocations()
	key := "leaf"
	if route == "inline" {
		key = `spec.templates["flow"].dag.tasks[work]`
	}
	want := &group.Inputs.Artifacts[0].ArtifactLocation
	found := false
	for _, location := range inv[key]["data"] {
		found = found || reflect.DeepEqual(location, want)
	}
	if !found {
		t.Fatal("call route lost forwarded location", inv)
	}
}

func TestHoldInputLocationsUnresolvedOrigin(t *testing.T) {
	for _, from := range []string{"{{tasks.producer.outputs.artifacts.data}}", "{{workflow.outputs.artifacts.data}}", "{{inputs.artifacts.missing}}"} {
		w := simpleWorkflow()
		w.Spec.Templates[0].Inputs.Artifacts = []wf.Artifact{{Name: "data"}}
		w.Spec.Templates = append(w.Spec.Templates, wf.Template{Name: "flow", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "work", Template: w.Spec.Entrypoint, Arguments: wf.Arguments{Artifacts: []wf.Artifact{{Name: "data", From: from}}}}}}})
		w.Spec.Entrypoint = "flow"
		g := newGraph(t.Context(), w, admissioncontract.PrepareRequest{}, Policy{})
		g.build()
		g.inventory = g.sources()
		locations := g.holdInputLocations()[w.Spec.Templates[0].Name]["data"]
		if len(locations) != 1 || locations[0] != nil {
			t.Fatal("runtime origin was guessed", locations)
		}
	}
}

func TestHoldInputLocationsMultipleInvocations(t *testing.T) {
	w := simpleWorkflow()
	name := w.Spec.Entrypoint
	w.Spec.Templates[0].Inputs.Artifacts = []wf.Artifact{{Name: "data", ArtifactLocation: wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: "unused default"}}}}
	group := wf.Template{Name: "flow", DAG: &wf.DAGTemplate{}}
	for _, value := range []string{"first", "second"} {
		group.DAG.Tasks = append(group.DAG.Tasks, wf.DAGTask{Name: value, Template: name, Arguments: wf.Arguments{Artifacts: []wf.Artifact{{Name: "data", ArtifactLocation: wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: value}}}}}})
	}
	w.Spec.Templates = append(w.Spec.Templates, group)
	w.Spec.Entrypoint = "flow"
	g := newGraph(t.Context(), w, admissioncontract.PrepareRequest{}, Policy{})
	g.build()
	g.inventory = g.sources()
	values := g.holdInputLocations()[name]["data"]
	if len(values) != 2 || values[0].Raw.Data != "first" || values[1].Raw.Data != "second" {
		t.Fatal("calls were lost or declaration overrode arguments", values)
	}
}

func TestHoldInputLocationsIgnoreInspectionOnlyHooks(t *testing.T) {
	for _, route := range []string{"workflow", "dag", "steps"} {
		t.Run(route, func(t *testing.T) {
			w := simpleWorkflow()
			name := w.Spec.Entrypoint
			location := wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: "reachable literal"}}
			w.Spec.Templates[0].Inputs.Artifacts = []wf.Artifact{{Name: "data", ArtifactLocation: location}}
			args := wf.Arguments{Artifacts: []wf.Artifact{{Name: "data", ArtifactLocation: location}}}
			shadow := wf.LifecycleHooks{"exit": {Template: name, Arguments: wf.Arguments{Artifacts: []wf.Artifact{{Name: "data"}}}}}
			group := wf.Template{Name: "flow", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "work", Template: name, Arguments: args}}}}
			switch route {
			case "workflow":
				w.Spec.OnExit, w.Spec.Hooks = "cleanup", shadow
			case "dag":
				group.DAG.Tasks[0].OnExit, group.DAG.Tasks[0].Hooks = "cleanup", shadow
			case "steps":
				group.DAG = nil
				group.Steps = []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{Name: "work", Template: name, Arguments: args, OnExit: "cleanup", Hooks: shadow}}}}
			}
			w.Spec.Templates = append(w.Spec.Templates, group, wf.Template{Name: "cleanup", Container: &core.Container{}})
			w.Spec.Entrypoint = "flow"
			g := newGraph(t.Context(), w, admissioncontract.PrepareRequest{}, Policy{})
			g.build()
			g.inventory = g.sources()
			locations := g.holdInputLocations()[name]["data"]
			if len(locations) != 1 || !reflect.DeepEqual(locations[0], &location) {
				t.Fatal("inspection-only hook contaminated executable locations", locations)
			}
		})
	}
}
