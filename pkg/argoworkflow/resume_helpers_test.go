package argoworkflow

import (
	"reflect"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	core "k8s.io/api/core/v1"
)

func TestResumeHelperImageExceptionIsNarrow(t *testing.T) {
	for _, helper := range []string{"oberth-hold-install", "oberth-pod-evidence", "oberth-secret-install"} {
		for _, shape := range []string{"root", "steps", "dag"} {
			t.Run(helper+"/"+shape, func(t *testing.T) {
				checkResumeHelperImageException(t, helper, shape)
			})
		}
	}
}

func checkResumeHelperImageException(t *testing.T, helper, shape string) {
	t.Helper()
	leaf := wf.Template{Container: &core.Container{Image: "build:1", Command: []string{"true"}}, InitContainers: []wf.UserContainer{
		{Container: core.Container{Name: helper, Image: "helper:old", Command: []string{"install"}}},
		{Container: core.Container{Name: "bootstrap", Image: "setup:1", Command: []string{"true"}}},
	}}
	x := admissioncontract.PreparedView{Workflow: &wf.Workflow{Spec: wf.WorkflowSpec{Templates: []wf.Template{leaf}}}}
	switch shape {
	case "steps":
		x.Workflow.Spec.Templates[0] = wf.Template{Steps: []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{Inline: &leaf}}}}}
	case "dag":
		x.Workflow.Spec.Templates[0] = wf.Template{DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Inline: &leaf}}}}
	}
	y := x.Clone()
	resumeTestLeaf(y.Workflow, shape).InitContainers[0].Image = "helper:new"
	before := x.Clone()
	if path := ExecutionDifference(x, y); path != "" || !reflect.DeepEqual(x, before) {
		t.Fatal("helper upgrade changed execution or mutated the seal", path)
	}
	for _, change := range []string{"command", "main image", "authored init", "helper presence", "unknown helper"} {
		altered := y.Clone()
		l := resumeTestLeaf(altered.Workflow, shape)
		switch change {
		case "command":
			l.InitContainers[0].Command = []string{"other"}
		case "main image":
			l.Container.Image = "build:2"
		case "authored init":
			l.InitContainers[1].Image = "setup:2"
		case "helper presence":
			l.InitContainers = nil
		case "unknown helper":
			l.InitContainers[0].Name = "oberth-future-helper"
		}
		if path := ExecutionDifference(x, altered); !strings.HasPrefix(path, "spec.templates[0].") {
			t.Fatal("execution change lost its field", change, path)
		}
	}
}

func resumeTestLeaf(w *wf.Workflow, shape string) *wf.Template {
	switch shape {
	case "steps":
		return w.Spec.Templates[0].Steps[0].Steps[0].Inline
	case "dag":
		return w.Spec.Templates[0].DAG.Tasks[0].Inline
	default:
		return &w.Spec.Templates[0]
	}
}

func TestResumeAuthoredHelperNamesRefused(t *testing.T) {
	for _, name := range []string{"oberth-hold-install", "oberth-pod-evidence", "oberth-secret-install"} {
		w := simpleWorkflow()
		w.Spec.Templates[0].InitContainers = []wf.UserContainer{{Container: core.Container{Name: name, Image: "build:1", Command: []string{"true"}}}}
		_, err := Prepare(t.Context(), requestFor(t, w), Policy{}, identityHooks())
		requireCode(t, err, "reserved")
	}
}
