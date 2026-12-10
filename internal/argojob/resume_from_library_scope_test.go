package argojob

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestResumeFromStepLibraryInvocationHookRetry(t *testing.T) {
	for _, steps := range []bool{false, true} {
		t.Run(map[bool]string{false: "dag", true: "steps"}[steps], func(t *testing.T) {
			w, _, _ := upstreamGraph()
			w.Spec.Templates = append(w.Spec.Templates, wf.Template{Name: "retry-hook"})
			parent := wf.NodeStatus{ID: "library", Name: "pipeline.library", Type: wf.NodeTypeDAG, TemplateRef: &wf.TemplateRef{Name: "shared", Template: "main"}}
			child := wf.NodeStatus{ID: "gen", Name: "pipeline.library.gen", Type: wf.NodeTypePod, TemplateScope: "namespaced/shared", TemplateName: "plain"}
			main := wf.Template{Name: "main", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "gen", Template: "plain", OnExit: "retry-hook"}}}}
			if steps {
				main.DAG = nil
				main.Steps = []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{Name: "gen", Template: "plain", Hooks: wf.LifecycleHooks{wf.ExitLifecycleEvent: {Template: "retry-hook"}}}}}}
				child.Name = "pipeline.library[0].gen"
			}
			w.Status.Nodes = wf.Nodes{parent.ID: parent, child.ID: child}
			w.Status.StoredTemplates = map[string]wf.Template{"namespaced/shared/main": main, "namespaced/shared/plain": {Name: "plain"}, "namespaced/shared/retry-hook": {Name: "retry-hook", RetryStrategy: &wf.RetryStrategy{}}}
			retry := w.DeepCopy()
			delete(retry.Status.Nodes, child.ID)
			err := checkFromRetries(w, retry)
			if err == nil || publicerr.Classify(err).Reason() != "rerun from step: retry in reset scope" {
				t.Fatal("library invocation hook escaped retry refusal", err)
			}
		})
	}
}
