package argoworkflow

import (
	"testing"

	"k8s.io/apimachinery/pkg/util/intstr"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
)

func TestHoldRetryPolicyMatchesPinnedController(t *testing.T) {
	t.Parallel()
	command := controllerFixture.Command(controllerContext(t), t, "-test.run=^TestOberthErrorRetryPolicies$", "-test.v")
	if raw, err := controllerOutput(command); err != nil {
		t.Fatalf("pinned retry policy: %v\n%s", err, raw)
	} else {
		t.Log(string(raw))
	}
	for _, policy := range []wf.RetryPolicy{wf.RetryPolicyOnError, wf.RetryPolicyOnTransientError} {
		wantAttempt, wantLimit := "0", "0"
		if policy == wf.RetryPolicyOnTransientError {
			wantAttempt, wantLimit = "{{retries}}", "2"
		}
		attempt, limit, reason := HoldRetryControl(&wf.RetryStrategy{RetryPolicy: policy, Limit: new(intstr.FromInt(2))})
		if reason != "" || attempt != wantAttempt || limit != wantLimit {
			t.Fatal("arming contradicts the native failure retry decision", policy, attempt, limit, reason)
		}
	}
}

func TestHoldRetryAncestorMatchesPinnedController(t *testing.T) {
	t.Parallel()
	command := controllerFixture.Command(controllerContext(t), t, "-test.run=^TestOberthErrorRetryDAGReplaysFailedChild$", "-test.v")
	if raw, err := controllerOutput(command); err != nil {
		t.Fatalf("pinned group retry: %v\n%s", err, raw)
	} else {
		t.Log(string(raw))
	}
	u := holdInvocations{}
	n := &node{template: &wf.Template{RetryStrategy: &wf.RetryStrategy{RetryPolicy: wf.RetryPolicyOnError}, DAG: &wf.DAGTemplate{FailFast: new(false)}}}
	if reason := u.groupRetryRefusal(n); reason != holdReplayableGroup {
		t.Fatal("arming contradicts the native group retry decision", reason)
	}
}

func TestHoldZeroRetryMatchesPinnedController(t *testing.T) {
	t.Parallel()
	command := controllerFixture.Command(controllerContext(t), t, "-test.run=^TestOberthZeroRetryLimits$", "-test.v")
	if raw, err := controllerOutput(command); err != nil {
		t.Fatalf("pinned zero retry limit: %v\n%s", err, raw)
	} else {
		t.Log(string(raw))
	}
}
