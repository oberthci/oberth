package app_test

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestAssistOfferKeepsParameterizedStepDeadlineNative(t *testing.T) {
	f := newFixture(t)
	f.d.AssistDefault = true
	useNativeAssist(t, f, true)
	w := workflow()
	step := &w.Spec.Templates[0]
	step.Inputs.Parameters = []wf.Parameter{{Name: "limit", Default: wf.AnyStringPtr("60")}}
	step.ActiveDeadlineSeconds = new(intstr.FromString("{{inputs.parameters.limit}}"))
	f.setDocument(w)
	s := f.new(t)
	receipt := f.gate(t, s)
	out, err := s.Deliver(t.Context(), receipt)
	if err != nil || len(out.Outcomes) != 1 || out.Outcomes[0].State != "started" || f.creates.Load() != 1 {
		t.Fatal("parameter refused", out, err)
	}
	requireOrdinaryOfferRun(t, f)
	run, err := f.runs.Run(t.Context(), "r1")
	if err != nil || len(run.Admission.Plan.Entries) != 1 {
		t.Fatal(err)
	}
	entry := run.Admission.Plan.Entries[0]
	if entry.HoldRefusal != "has unresolved step limit" {
		t.Fatalf("refusal %q", entry.HoldRefusal)
	}
}
