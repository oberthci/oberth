package argoworkflow

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestHoldZeroRetryLimitNeedsCanonicalProof(t *testing.T) {
	limits := []intstr.IntOrString{intstr.FromInt(0), intstr.FromInt(1), intstr.FromInt(-1)}
	for _, value := range []string{"0", "00", "+0", "-0", " 0 ", "4294967296", "-4294967296", "8589934592", "1", "-1", "", "{{inputs.parameters.limit}}", "{{=0}}", "invalid"} {
		limits = append(limits, intstr.FromString(value))
	}
	for _, limit := range limits {
		r := &wf.RetryStrategy{Limit: &limit, RetryPolicy: wf.RetryPolicyAlways}
		zero := limit == intstr.FromInt(0) || limit == intstr.FromString("0")
		bounded := zero || limit == intstr.FromInt(1) || limit == intstr.FromString("1")
		if got := holdRetryRefusal(r); (got == "") != bounded || holdMayReplay(r) == zero {
			t.Fatal("retry limit lacks a canonical no-replay proof", limit, got)
		}
		u := holdInvocations{}
		n := &node{template: &wf.Template{RetryStrategy: r, DAG: &wf.DAGTemplate{}}}
		if got := u.groupRetryRefusal(n); (got == "") != zero {
			t.Fatal("group retry limit lacks a canonical no-replay proof", limit, got)
		}
	}
	if holdMayReplay(nil) || !holdMayReplay(&wf.RetryStrategy{}) {
		t.Fatal("only an absent strategy proves no retry bound")
	}
	unknown := &wf.RetryStrategy{Limit: new(intstr.FromInt(0)), RetryPolicy: "unrecognized"}
	if holdRetryRefusal(unknown) != holdRetryUnsupported {
		t.Fatal("zero limit bypassed unsupported policy")
	}
}

func TestHoldFalseRetryExpressionNeedsNativeProof(t *testing.T) {
	for _, expression := range []string{"false", " false ", "true", "1 == 2", "inputs.parameters.retry == 'false'", "invalid"} {
		r := &wf.RetryStrategy{Expression: expression, RetryPolicy: wf.RetryPolicyAlways}
		literalFalse := expression == "false" || expression == " false "
		if got := holdRetryRefusal(r); (got == "") != literalFalse || holdMayReplay(r) == literalFalse {
			t.Fatal("retry expression lacks a literal no-replay proof", expression, got)
		}
	}
}
