package controller

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/util/logging"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestOberthErrorRetryPolicies(t *testing.T) {
	for _, policy := range []wf.RetryPolicy{wf.RetryPolicyOnError, wf.RetryPolicyOnTransientError} {
		for _, phase := range []wf.NodePhase{wf.NodeFailed, wf.NodeError} {
			t.Run(string(policy)+"/"+string(phase), func(t *testing.T) {
				ctx := logging.TestContext(t.Context())
				cancel, controller := newController(ctx)
				defer cancel()
				w := wf.MustUnmarshalWorkflow(helloWorldWf)
				woc := newWorkflowOperationCtx(ctx, w, controller)
				parent := woc.initializeNode(ctx, "retry", wf.NodeTypeRetry, "", &wf.WorkflowStep{}, "", wf.NodeRunning, &wf.NodeFlag{}, true)
				child := woc.initializeNode(ctx, "retry(0)", wf.NodeTypePod, "", &wf.WorkflowStep{}, "", phase, &wf.NodeFlag{Retried: true}, true)
				child.Message = "i/o timeout"
				child.Outputs = &wf.Outputs{ExitCode: new("7")}
				woc.wf.Status.Nodes[child.ID] = *child
				woc.addChildNode(ctx, parent.Name, child.Name)
				updated := woc.wf.Status.Nodes[parent.ID]
				parent = &updated
				retry := wf.RetryStrategy{Limit: new(intstr.FromInt(2)), RetryPolicy: policy}
				got, _, err := woc.processNodeRetries(ctx, parent, retry, &executeTemplateOpts{})
				want := wf.NodeRunning
				if policy == wf.RetryPolicyOnError && phase == wf.NodeFailed {
					want = wf.NodeFailed
				}
				if err != nil || got.Phase != want {
					t.Fatal("unexpected native retry decision for main exit 7", policy, phase, got, err)
				}
			})
		}
	}
}
