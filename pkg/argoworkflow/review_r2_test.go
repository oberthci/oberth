package argoworkflow

import (
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"testing"
)

func TestReviewR2SimpleParameterTagsRemainEligible(t *testing.T) {
	for _, name := range []string{"1-message", "foo--bar", "normal"} {
		t.Run(name, func(t *testing.T) {
			w := simpleWorkflow()
			w.Spec.Arguments.Parameters = []wf.Parameter{{Name: name, Value: wf.AnyStringPtr("ordinary")}}
			w.Spec.Templates[0].Container.Args = []string{"{{workflow.parameters." + name + "}}"}
			p, err := Prepare(t.Context(), requestFor(t, w), Policy{}, identityHooks())
			if err != nil {
				t.Fatal("ordinary workflow rejected", err)
			}
			e := p.View().Plan.Entries[0]
			if e.ResultConsumed || !e.HoldEligible {
				t.Fatalf("ordinary parameter disables hold: %+v", e)
			}
		})
	}
}

func TestReviewR2AnnotationExpressionIsNotCode(t *testing.T) {
	w := simpleWorkflow()
	w.Spec.PodMetadata = &wf.Metadata{Annotations: map[string]string{"expression": "hello world"}}
	p, err := Prepare(t.Context(), requestFor(t, w), Policy{}, identityHooks())
	if err != nil {
		t.Fatal("ordinary workflow rejected", err)
	}
	e := p.View().Plan.Entries[0]
	if e.ResultConsumed || !e.HoldEligible {
		t.Fatalf("annotation text disables hold: %+v", e)
	}
}
