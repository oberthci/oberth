package argoworkflow

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestHoldFinalRetryEligibility(t *testing.T) {
	for _, policy := range []wf.RetryPolicy{"", wf.RetryPolicyOnFailure, wf.RetryPolicyAlways, wf.RetryPolicyOnTransientError} {
		for _, limit := range []intstr.IntOrString{intstr.FromInt(2), intstr.FromString("2")} {
			r := &wf.RetryStrategy{RetryPolicy: policy, Limit: &limit, Backoff: &wf.Backoff{Duration: "30s", Factor: new(intstr.FromInt(2)), Cap: "2m"}}
			if reason := holdRetryRefusal(r); reason != "" {
				t.Fatalf("finite final attempt refused: %s %v: %s", policy, limit, reason)
			}
			if !holdMayReplay(r) {
				t.Fatal("leaf eligibility erased native replay for group/storage scopes")
			}
		}
	}
}

func TestHoldFinalRetryControl(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		r                      *wf.RetryStrategy
		attempt, limit, reason string
	}{
		{"none", nil, "0", "0", ""},
		{"on failure", &wf.RetryStrategy{Limit: new(intstr.FromInt(2)), RetryPolicy: wf.RetryPolicyOnFailure}, "{{retries}}", "2", ""},
		{"always", &wf.RetryStrategy{Limit: new(intstr.FromString("2")), RetryPolicy: wf.RetryPolicyAlways, Expression: " true "}, "{{retries}}", "2", ""},
		{"default", &wf.RetryStrategy{Limit: new(intstr.FromInt(2))}, "{{retries}}", "2", ""},
		{"expression default", &wf.RetryStrategy{Limit: new(intstr.FromInt(1)), Expression: "true"}, "{{retries}}", "1", ""},
		{"on error", &wf.RetryStrategy{RetryPolicy: wf.RetryPolicyOnError, Expression: "lastRetry.exitCode == '7'"}, "0", "0", ""},
		{"zero", &wf.RetryStrategy{Limit: new(intstr.FromInt(0)), Expression: "lastRetry.exitCode == '7'"}, "0", "0", ""},
		{"false", &wf.RetryStrategy{Expression: " false ", RetryPolicy: wf.RetryPolicyAlways}, "0", "0", ""},
		{"unlimited transient", &wf.RetryStrategy{RetryPolicy: wf.RetryPolicyOnTransientError}, "", "", "has unresolved retry limit"},
		{"unlimited", &wf.RetryStrategy{}, "", "", "has unresolved retry limit"},
		{"parameter", &wf.RetryStrategy{Limit: new(intstr.FromString("{{inputs.parameters.limit}}"))}, "", "", "has unresolved retry limit"},
		{"overflow", &wf.RetryStrategy{Limit: new(intstr.FromString("4294967298"))}, "", "", "has unresolved retry limit"},
		{"child count overflow", &wf.RetryStrategy{Limit: new(intstr.FromInt(1<<31 - 1))}, "", "", "has unresolved retry limit"},
		{"noncanonical", &wf.RetryStrategy{Limit: new(intstr.FromString("02"))}, "", "", "has unresolved retry limit"},
		{"negative", &wf.RetryStrategy{Limit: new(intstr.FromInt(-1))}, "", "", "has unresolved retry limit"},
		{"whitespace expression", &wf.RetryStrategy{Limit: new(intstr.FromInt(2)), Expression: " "}, "", "", "has retry expression"},
		{"expression", &wf.RetryStrategy{Limit: new(intstr.FromInt(2)), Expression: "lastRetry.exitCode == '7'"}, "", "", "has retry expression"},
		{"max duration", &wf.RetryStrategy{Limit: new(intstr.FromInt(2)), Backoff: &wf.Backoff{Duration: "1s", MaxDuration: "1m"}}, "", "", "has retry max duration"},
		{"transient", &wf.RetryStrategy{Limit: new(intstr.FromInt(2)), RetryPolicy: wf.RetryPolicyOnTransientError}, "{{retries}}", "2", ""},
		{"unknown", &wf.RetryStrategy{Limit: new(intstr.FromInt(2)), RetryPolicy: "unknown"}, "", "", "has unsupported retry policy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attempt, limit, reason := HoldRetryControl(tc.r)
			if attempt != tc.attempt || limit != tc.limit || reason != tc.reason || len(reason) > 40 {
				t.Fatal(attempt, limit, reason)
			}
		})
	}
}

func TestHoldFinalRetryAncestorsStayRefused(t *testing.T) {
	for _, shape := range []string{"dag", "steps"} {
		for _, retry := range []*wf.RetryStrategy{
			{RetryPolicy: wf.RetryPolicyOnFailure, Limit: new(intstr.FromInt(2))},
			{RetryPolicy: wf.RetryPolicyAlways, Limit: new(intstr.FromInt(2)), Expression: "lastRetry.exitCode == '7'"},
			{RetryPolicy: wf.RetryPolicyOnFailure, Limit: new(intstr.FromInt(2)), Backoff: &wf.Backoff{Duration: "1s", MaxDuration: "1m"}},
			{RetryPolicy: wf.RetryPolicyOnFailure, Limit: new(intstr.FromString("{{inputs.parameters.limit}}"))},
		} {
			w := holdInvocationWorkflow(shape)
			w.Spec.Templates[1].RetryStrategy = retry
			for _, entry := range holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries {
				if entry.HoldEligible || entry.UnarmedReason() != "not armed: inside replayable group" {
					t.Fatal("leaf final-attempt rule escaped into retrying ancestor", shape, retry, entry)
				}
			}
		}
	}
}
