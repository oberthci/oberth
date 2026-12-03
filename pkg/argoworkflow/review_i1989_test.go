package argoworkflow

import (
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"testing"
)

func TestReviewI1989ExpressionLiteral(t *testing.T) {
	for _, text := range []string{"{{='outputs.result'}}", "{{=sprig.upper('outputs.result')}}", "{{='tasks.producer.outputs.result'}}"} {
		t.Run(text, func(t *testing.T) {
			w := simpleWorkflow()
			w.Spec.Templates[0].Container.Args = []string{text}
			prepared, err := Prepare(t.Context(), requestFor(t, w), Policy{}, identityHooks())
			if err != nil {
				t.Fatal("ordinary workflow rejected", err)
			}
			e := prepared.View().Plan.Entries[0]
			if e.ResultConsumed || !e.HoldEligible {
				t.Fatalf("literal expression disables hold: %+v", e)
			}
		})
	}
}

func TestReviewI1989RawExpressionConsumer(t *testing.T) {
	w := simpleWorkflow()
	producer := w.Spec.Templates[0]
	producer.Name = "producer"
	w.Spec.Templates = []wf.Template{{Name: "main", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "producer", Template: "producer"}}}, Outputs: wf.Outputs{Parameters: []wf.Parameter{{Name: "value", ValueFrom: &wf.ValueFrom{Expression: "tasks.producer.outputs.result"}}}}}, producer}
	prepared, err := Prepare(t.Context(), requestFor(t, w), Policy{}, identityHooks())
	if err != nil {
		t.Fatal("ordinary workflow rejected", err)
	}
	for _, e := range prepared.View().Plan.Entries {
		if e.Template == "producer" && !e.ResultConsumed {
			t.Fatalf("actual result consumer remains armed: %+v", e)
		}
	}
}
