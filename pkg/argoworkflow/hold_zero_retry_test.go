package argoworkflow

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestHoldZeroRetryLimitNeedsNativeProof(t *testing.T) {
	for _, value := range []string{"0", "00", "+0", "-0", "1", "-1", "", "{{inputs.parameters.limit}}", "{{=0}}", "invalid"} {
		r := &wf.RetryStrategy{Limit: new(intstr.FromString(value)), RetryPolicy: wf.RetryPolicyAlways}
		zero := value == "0" || value == "00" || value == "+0" || value == "-0"
		if got := holdRetryRefusal(r); (got == "") != zero {
			t.Fatal("retry limit was not proved by the native parser", value, got)
		}
	}
	if holdRetryDisabled(nil) || holdRetryDisabled(&wf.RetryStrategy{}) {
		t.Fatal("absent limit proves no retry bound")
	}
	unknown := &wf.RetryStrategy{Limit: new(intstr.FromInt(0)), RetryPolicy: "unrecognized"}
	if holdRetryRefusal(unknown) != holdRetryUnsupported {
		t.Fatal("zero limit bypassed unsupported policy")
	}
}

func TestHoldFalseRetryExpressionNeedsNativeProof(t *testing.T) {
	for _, expression := range []string{"false", " false ", "true", "1 == 2", "inputs.parameters.retry == 'false'", "invalid"} {
		r := &wf.RetryStrategy{Expression: expression, RetryPolicy: wf.RetryPolicyAlways}
		if got := holdRetryRefusal(r); (got == "") != (expression == "false" || expression == " false ") {
			t.Fatal("retry expression lacks a literal no-replay proof", expression, got)
		}
	}
}
