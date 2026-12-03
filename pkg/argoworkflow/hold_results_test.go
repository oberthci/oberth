package argoworkflow

import "testing"

func TestHoldExpressionResultReferences(t *testing.T) {
	for _, tc := range []struct {
		path, value string
		consumed    bool
	}{
		{".valueFrom.expression", "tasks.producer.outputs.result", true},
		{".valueFrom.expression", "'tasks.producer.outputs.result'", false},
		{".fromExpression", "steps['producer']['outputs']['result']", true},
		{".fromExpression", "sprig.upper('outputs.result')", false},
		{".args[0]", "{{=sprig.upper(tasks['producer'].outputs.result)}}", true},
		{".args[0]", "{{=sprig.upper('outputs.result')}}", false},
		{".args[0]", "outputs.result {{workflow.name}}", false},
		{".valueFrom.expression", "tasks[", true},
	} {
		t.Run(tc.path+"/"+tc.value, func(t *testing.T) {
			if got := holdValueConsumesResult(tc.path, tc.value); got != tc.consumed {
				t.Fatalf("result consumption = %t, want %t", got, tc.consumed)
			}
		})
	}
}
