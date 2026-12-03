package argoworkflow

import (
	"encoding/json"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
)

func TestHoldExpressionResultReferences(t *testing.T) {
	for _, tc := range []struct {
		rawExpression bool
		value         string
		consumed      bool
	}{
		{true, "tasks.producer.outputs.result", true},
		{true, "'tasks.producer.outputs.result'", false},
		{true, "steps['producer']['outputs']['result']", true},
		{true, "sprig.upper('outputs.result')", false},
		{false, "{{=sprig.upper(tasks['producer'].outputs.result)}}", true},
		{false, "{{=sprig.upper('outputs.result')}}", false},
		{false, "outputs.result {{workflow.name}}", false},
		{true, "tasks[", true},
	} {
		t.Run(tc.value, func(t *testing.T) {
			if got := holdValueConsumesResult(tc.rawExpression, tc.value); got != tc.consumed {
				t.Fatalf("result consumption = %t, want %t", got, tc.consumed)
			}
		})
	}
}

func TestHoldResultTagsInJSONItems(t *testing.T) {
	for _, text := range []string{"hello world", "tasks.producer.outputs.result", "{{tasks.producer.outputs.result}}"} {
		w := simpleWorkflow()
		item, err := json.Marshal(map[string]string{"expression": text, "fromExpression": text})
		if err != nil {
			t.Fatal(err)
		}
		w.Spec.Templates[0].Steps = []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{WithItems: []wf.Item{{Value: item}}}}}}
		g := &graph{workflow: w}
		if got, want := g.consumesResult(), text == "{{tasks.producer.outputs.result}}"; got != want {
			t.Fatalf("item %q consumes result = %t, want %t", text, got, want)
		}
	}
}
