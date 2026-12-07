package argojob_test

import (
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestClusterPodRefusalKeepsNativeDetail(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, message, reason string
		class                 stepmodel.FailureClass
		retry                 stepmodel.RetryAction
	}{
		{"missing_priority", `pods "" is forbidden: no PriorityClass with name fast was found`, `PriorityClass "fast" not found`, stepmodel.FailureAuthor, stepmodel.RetryNone},
		{"rbac", `pods "" is forbidden: User "controller" cannot create resource "pods"`, "Pod refused by the cluster", stepmodel.FailureInfrastructure, stepmodel.RetryRerun},
		{"pod_security", `pods "step" is forbidden: violates PodSecurity "baseline:latest": privileged`, "Pod refused by the cluster", stepmodel.FailureAuthor, stepmodel.RetryNone},
		{"missing_account", `pods "step" is forbidden: error looking up service account runs/missing: serviceaccount "missing" not found`, `ServiceAccount "missing" not found`, stepmodel.FailureAuthor, stepmodel.RetryNone},
		{"quota", `pods "step" is forbidden: exceeded quota: runs, requested: pods=1, used: pods=10, limited: pods=10`, "quota exceeded", stepmodel.FailureInfrastructure, stepmodel.RetryRerun},
	} {
		for _, phase := range []wf.NodePhase{wf.NodeFailed, wf.NodeError} {
			t.Run(tc.name+"/"+string(phase), func(t *testing.T) {
				w := nativeWorkflow()
				w.Status.Phase = wf.WorkflowFailed
				n := nativeNode("one", ".build", phase, 1)
				n.Message = tc.message
				w.Status.Nodes[n.ID] = n
				out := project(t, argojob.Projection{Workflow: w, Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build"}}}})
				step := out.Steps[0]
				wantReason := tc.reason
				if step.Status != stepmodel.StepFailed || step.DisplayReason != wantReason || (!strings.HasPrefix(tc.name, "missing_") && step.Detail != tc.message) || out.Failure == nil {
					t.Fatal(out)
				}
				if strings.HasPrefix(tc.name, "missing_") {
					checkMissingObjectRemedy(t, out.Failure, step.Detail)
				}
				if out.Failure.Class != tc.class || out.Failure.Retry.Action != tc.retry {
					t.Fatalf("failure = %+v, want class %s and retry %s", out.Failure, tc.class, tc.retry)
				}
			})
		}
	}
}

func checkMissingObjectRemedy(t *testing.T, failure *stepmodel.FailureRecord, detail string) {
	t.Helper()
	if failure.Retry.Detail != stepmodel.MissingObjectRemedy || !strings.Contains(detail, stepmodel.MissingObjectRemedy) {
		t.Fatalf("missing object retained rerun advice: %+v", failure)
	}
}
