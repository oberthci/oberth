package argoworkflow

import (
	"path/filepath"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func deadlineWorkflow() *wf.Workflow {
	w := simpleWorkflow()
	w.Spec.TemplateDefaults = &wf.Template{ActiveDeadlineSeconds: new(intstr.FromInt32(73))}
	w.Spec.Entrypoint = "graph"
	w.Spec.Templates = append(w.Spec.Templates,
		wf.Template{Name: "graph", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "run", Template: "sequence"}}}},
		wf.Template{Name: "sequence", Steps: []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{Name: "work", Template: "main"}}}}},
	)
	return w
}

func TestPinnedControllerAppliesDefaultPodDeadline(t *testing.T) {
	directory := t.TempDir()
	writeControllerJSON(t, directory, "deadline", deadlineWorkflow())
	command := controllerFixture.Command(controllerContext(t), t, "-test.count=1", "-test.timeout=180s", "-test.run=^TestOberthDefaultPodDeadline$", "-test.v")
	command.Env = append(command.Env, "OBERTH_DEADLINE_CASE="+filepath.Join(directory, "deadline.json"))
	out, err := controllerOutput(command)
	if err != nil {
		t.Fatalf("controller deadline test failed: %v\n%s", err, out)
	}
	t.Log(string(out))
}
