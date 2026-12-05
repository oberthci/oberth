package argojob_test

import (
	"fmt"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestAssistZeroRetryLimitArming(t *testing.T) {
	t.Parallel()
	for _, policy := range []wf.RetryPolicy{"", wf.RetryPolicyAlways, wf.RetryPolicyOnFailure, wf.RetryPolicyOnError, wf.RetryPolicyOnTransientError} {
		for _, scope := range []string{"leaf", "workflow", "defaults", "group", "override"} {
			for _, kind := range []string{"dag", "steps"} {
				t.Run(fmt.Sprintf("%s/%s/%s", policy, scope, kind), func(t *testing.T) {
					w := errorRetryWorkflow(t, policy, scope)
					zeroWorkflowRetries(w)
					if kind == "steps" {
						w.Spec.Templates[0].DAG = nil
						w.Spec.Templates[0].Steps = []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{Name: "validate", Template: "validate"}, {Name: "verify-immutability", Template: "verify-immutability"}}}}
					}
					checkErrorRetryArming(t, w, prepareExplicitCommands(t, w))
				})
			}
		}
	}
}

func zeroWorkflowRetries(w *wf.Workflow) {
	if w.Spec.RetryStrategy != nil {
		w.Spec.RetryStrategy.Limit = new(intstr.FromInt(0))
	}
	if w.Spec.TemplateDefaults != nil {
		w.Spec.TemplateDefaults.RetryStrategy.Limit = new(intstr.FromString("0"))
	}
	for i := range w.Spec.Templates {
		if r := w.Spec.Templates[i].RetryStrategy; r != nil {
			r.Limit = new(intstr.FromInt(0))
		}
	}
}

func TestAssistCommandLaunchFailureArming(t *testing.T) {
	for _, command := range [][]string{{"/work/src/missing-tool"}, {"/work/src/not-executable"}, {"tool-not-on-path"}} {
		w := retryRunWorkflow(t, "helm")
		for i := 1; i < len(w.Spec.Templates); i++ {
			w.Spec.Templates[i].Container.Command = command
		}
		checkErrorRetryArming(t, w, prepareExplicitCommands(t, w))
	}
}

func TestAssistFalseRetryExpressionArming(t *testing.T) {
	for _, scope := range []string{"leaf", "workflow", "defaults", "group", "override"} {
		w := errorRetryWorkflow(t, wf.RetryPolicyAlways, scope)
		if w.Spec.RetryStrategy != nil {
			w.Spec.RetryStrategy.Expression = "false"
		}
		if w.Spec.TemplateDefaults != nil {
			w.Spec.TemplateDefaults.RetryStrategy.Expression = " false "
		}
		for i := range w.Spec.Templates {
			if r := w.Spec.Templates[i].RetryStrategy; r != nil {
				r.Expression = "false"
			}
		}
		checkErrorRetryArming(t, w, prepareExplicitCommands(t, w))
	}
}

func TestHoldSharedVolumeZeroRetryOrdering(t *testing.T) {
	checkDisabledRetryStorage(t, &wf.RetryStrategy{Limit: new(intstr.FromInt(0)), RetryPolicy: wf.RetryPolicyAlways})
}

func TestHoldSharedVolumeFalseRetryOrdering(t *testing.T) {
	checkDisabledRetryStorage(t, &wf.RetryStrategy{Limit: new(intstr.FromInt(2)), RetryPolicy: wf.RetryPolicyAlways, Expression: "false"})
}

func checkDisabledRetryStorage(t *testing.T, retry *wf.RetryStrategy) {
	t.Helper()
	for _, shape := range []string{"tasks", "steps"} {
		for _, ordered := range []bool{false, true} {
			w := perRunVolumeTaintWorkflow(shape)
			scenario := "concurrent"
			if ordered {
				scenario = "ancestor"
			}
			setHoldVolumeOrdering(w, scenario)
			w.Spec.Templates[2].RetryStrategy = retry.DeepCopy()
			view := prepareDeadlineHold(t, w).View()
			for _, e := range view.Plan.Entries {
				if e.Name == "consume" && (e.HoldArmed != ordered || e.SecretRoute == ordered) {
					t.Fatal("disabled retries changed secret storage boundary", shape, scenario, e)
				}
			}
		}
	}
}
