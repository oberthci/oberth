package argojob

import (
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"testing"
)

func TestTimeoutHoldInheritedInlineDeadline(t *testing.T) {
	inline := &wf.Template{Container: &core.Container{Command: []string{"sh"}}}
	w := &wf.Workflow{Spec: wf.WorkflowSpec{TemplateDefaults: &wf.Template{ActiveDeadlineSeconds: new(intstr.FromInt(60)), Timeout: "2m"}, Templates: []wf.Template{{Name: "dag", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "inline", Inline: inline}}}}, {Name: "resource", Resource: &wf.ResourceTemplate{Action: "get"}}}}}
	if err := materializeHoldDeadlines(w); err != nil {
		t.Fatal(err)
	}
	for _, leaf := range []*wf.Template{inline, &w.Spec.Templates[0], &w.Spec.Templates[1]} {
		if leaf.ActiveDeadlineSeconds == nil || leaf.ActiveDeadlineSeconds.String() != "60" {
			t.Fatal("inherited deadline lost", leaf.Name)
		}
	}
	if w.Spec.TemplateDefaults.ActiveDeadlineSeconds != nil || w.Spec.TemplateDefaults.Timeout != "2m" {
		t.Fatal("native default retained or outer bound changed")
	}
}
