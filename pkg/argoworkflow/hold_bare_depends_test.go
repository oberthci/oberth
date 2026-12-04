package argoworkflow

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
)

func TestHoldBareDependencyOrdering(t *testing.T) {
	for _, syntax := range []string{"depends", "dependencies"} {
		for _, shape := range []string{"plain", "skipped", "daemon", "sidecar", "containerSet", "restartable init", "continued failure", "continued error"} {
			t.Run(syntax+"/"+shape, func(t *testing.T) {
				w := resourceOutputWorkflow()
				first, second := &w.Spec.Templates[0], &w.Spec.Templates[1]
				first.Resource, first.Container, first.Outputs = nil, second.Container.DeepCopy(), wf.Outputs{}
				first.Container.Args = nil
				group := &w.Spec.Templates[2]
				group.DAG.Tasks[1].Arguments, group.DAG.Tasks[1].Depends = wf.Arguments{}, ""
				if syntax == "depends" {
					group.DAG.Tasks[1].Depends = "produce"
				} else {
					group.DAG.Tasks[1].Dependencies = []string{"produce"}
				}
				setDependencyShape(first, &group.DAG.Tasks[0], shape)
				g := newGraph(t.Context(), w, requestFor(t, w), Policy{})
				g.build()
				order := g.holdVolumeOrder()
				if order.before(g.byKey["producer"], g.byKey["consumer"]) != (shape == "plain" || shape == "skipped") {
					t.Fatal("bare dependency proved unsafe ordering", shape)
				}
			})
		}
	}
}

func setDependencyShape(first *wf.Template, task *wf.DAGTask, shape string) {
	switch shape {
	case "skipped":
		task.When = "false"
	case "daemon":
		first.Daemon = new(true)
	case "sidecar":
		first.Sidecars = []wf.UserContainer{{Container: core.Container{Name: "running"}}}
	case "containerSet":
		first.Container, first.ContainerSet = nil, &wf.ContainerSetTemplate{Containers: []wf.ContainerNode{{Container: core.Container{Name: "main"}}, {Container: core.Container{Name: "running"}}}}
	case "restartable init":
		first.InitContainers = []wf.UserContainer{{Container: core.Container{Name: "running", RestartPolicy: new(core.ContainerRestartPolicyAlways)}}}
	case "continued failure":
		task.ContinueOn = &wf.ContinueOn{Failed: true}
	case "continued error":
		task.ContinueOn = &wf.ContinueOn{Error: true}
	}
}
