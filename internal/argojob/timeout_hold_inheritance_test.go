package argojob

import (
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/pkg/argoworkflow/defaults"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestTimeoutHoldInheritedInlineDeadline(t *testing.T) {
	inline := &wf.Template{Container: &core.Container{Command: []string{"sh"}}}
	w := &wf.Workflow{Spec: wf.WorkflowSpec{TemplateDefaults: &wf.Template{ActiveDeadlineSeconds: new(intstr.FromInt(60)), Timeout: "2m"}, Templates: []wf.Template{{Name: "dag", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "inline", Inline: inline}}}}, {Name: "resource", Resource: &wf.ResourceTemplate{Action: "get"}}}}}
	if err := eachTemplate(w, func(leaf *wf.Template, _ string) error {
		if holdMain(leaf) == nil {
			return nil
		}
		return armHold(t.Context(), nativeLeaf{workflow: w, template: leaf}, nativebinding.Preparation{Assist: true, HoldTTL: time.Minute, HoldNoticeTTL: time.Minute, HelperImage: "helper"}, admissioncontract.PlanEntry{HoldEligible: true})
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		leaf *wf.Template
		want string
	}{{inline, "180"}, {&w.Spec.Templates[0], "60"}, {&w.Spec.Templates[1], "60"}} {
		effective, err := defaults.Template(w.Spec.TemplateDefaults, tc.leaf)
		if err != nil || effective.ActiveDeadlineSeconds == nil || effective.ActiveDeadlineSeconds.String() != tc.want || effective.Timeout != "2m" {
			t.Fatal("inherited native deadline lost", tc.leaf.Name, err)
		}
	}
	if w.Spec.TemplateDefaults.ActiveDeadlineSeconds == nil || w.Spec.TemplateDefaults.ActiveDeadlineSeconds.String() != "60" || w.Spec.TemplateDefaults.Timeout != "2m" {
		t.Fatal("native default changed")
	}
	if armedEnvironment(inline.Container)["OBERTH_HOLD_DEADLINE_SECONDS"].Value != "60" {
		t.Fatal("inherited helper budget lost")
	}
}
