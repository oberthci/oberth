package argojob_test

import (
	"encoding/json"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestHoldSharedVolumeNestedFailureDependsAdmission(t *testing.T) {
	t.Parallel()
	for _, invocation := range []string{"template", "inline", "templateRef"} {
		for _, wrapper := range []string{"direct", "dag", "steps"} {
			for _, expression := range []string{"consume.Failed", "consume.Errored", "consume", "!consume.Failed", "consume.Succeeded || consume.Failed", "consume.Succeeded", "(consume.Succeeded && consume.Succeeded)", ""} {
				t.Run(invocation+"/"+wrapper+"/"+expression, func(t *testing.T) {
					t.Parallel()
					checkNestedFailureDepends(t, invocation, wrapper, expression)
				})
			}
		}
	}
}

func checkNestedFailureDepends(t *testing.T, invocation, wrapper, expression string) {
	t.Helper()
	w, templates := nestedFailureDependsWorkflow(invocation, wrapper, expression)
	document, err := json.Marshal(w)
	compositionOK(t, err)
	view := prepareDeadlineDocument(t, document, templates...).View()
	safe := expression == "" || expression == "consume" || expression == "consume.Succeeded" || expression == "(consume.Succeeded && consume.Succeeded)"
	found := false
	for _, entry := range view.Plan.Entries {
		if entry.Name == "consume" {
			found = true
			checkNestedVolumeConsumer(t, entry, safe, safe && invocation != "templateRef")
		}
	}
	if !found {
		t.Fatal("nested consumer missing from sealed plan", view.Plan)
	}
	armed := 2 // Handler and patch-only secret producer.
	if safe {
		armed++
	}
	if invocation == "templateRef" {
		armed = 1 // The local secret producer is patch-only; external templates are not rewritten.
	}
	checkArmingFloor(t, view.Plan, armed, 3)
	checkArmedWrappers(t, view)
}

func checkNestedVolumeConsumer(t *testing.T, entry admissioncontract.PlanEntry, safe, armed bool) {
	t.Helper()
	if entry.HoldEligible != safe || entry.HoldArmed != armed || entry.SecretRoute == safe {
		t.Fatalf("nested DAG success incorrectly proved consumer success: eligible=%t armed=%t secret=%t: %+v", entry.HoldEligible, entry.HoldArmed, entry.SecretRoute, entry)
	}
	if !safe && entry.HoldRefusal != "input from a secret step" {
		t.Fatal("nested failure lost its secret-volume refusal", entry)
	}
}

func nestedFailureDependsWorkflow(invocation, wrapper, expression string) (*wf.Workflow, []*wf.WorkflowTemplate) {
	w := perRunVolumeTaintWorkflow("tasks")
	w.Spec.Templates[0].Container.Args = []string{"--", "sh", "-ec", `cat "$OBERTH_SECRET_1" > /shared/data`}
	consumer := &w.Spec.Templates[1]
	consumer.Container.Command = []string{"sh", "-ec"}
	consumer.Container.Args = []string{"if [ -f /shared/data ]; then cat /shared/data; fi; exit 7"}
	handler := *consumer.DeepCopy()
	handler.Name, handler.Container.Args, handler.Container.VolumeMounts = "handler", []string{"true"}, nil
	inner := wf.Template{Name: "inner", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{
		{Name: "consume", Template: consumer.Name},
		// A skipped failure handler lets inner succeed with a failed consumer.
		// Native retry can then replay consume on the claim after produce ran.
		{Name: "handle", Template: handler.Name, Depends: expression, When: "false"},
	}}}
	if expression == "" {
		inner.DAG.Tasks[1].Dependencies = []string{"consume"}
	}
	call := wf.DAGTask{Name: "inner", Template: inner.Name}
	var templates []*wf.WorkflowTemplate
	switch invocation {
	case "template":
		w.Spec.Templates = append(w.Spec.Templates, inner, handler)
	case "inline":
		call.Template, call.Inline = "", &inner
		w.Spec.Templates = append(w.Spec.Templates, handler)
	case "templateRef":
		call.Template, call.TemplateRef = "", &wf.TemplateRef{Name: "tools", Template: inner.Name}
		templates = []*wf.WorkflowTemplate{{ObjectMeta: meta.ObjectMeta{Name: "tools", Namespace: "ci", UID: "tools-uid", ResourceVersion: "1"}, Spec: wf.WorkflowSpec{Templates: []wf.Template{inner, *consumer.DeepCopy(), handler}}}}
		w.Spec.Templates = append(w.Spec.Templates[:1], w.Spec.Templates[2:]...)
	}
	if wrapper != "direct" {
		group := wf.Template{Name: "wrapper", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{call}}}
		if wrapper == "steps" {
			group.DAG = nil
			group.Steps = []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{Name: call.Name, Template: call.Template, TemplateRef: call.TemplateRef, Inline: call.Inline}}}}
		}
		w.Spec.Templates = append(w.Spec.Templates, group)
		call = wf.DAGTask{Name: "inner", Template: group.Name}
	}
	for i := range w.Spec.Templates {
		if w.Spec.Templates[i].Name == "pipeline" {
			w.Spec.Templates[i].DAG.Tasks = []wf.DAGTask{call, {Name: "produce", Template: "policy-names-pass", Depends: "inner.Succeeded"}}
		}
	}
	return w, templates
}
