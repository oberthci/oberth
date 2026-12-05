package controller

import (
	"fmt"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/util/logging"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestOberthZeroRetryLimits(t *testing.T) {
	for _, policy := range []wf.RetryPolicy{"", wf.RetryPolicyAlways, wf.RetryPolicyOnFailure, wf.RetryPolicyOnError, wf.RetryPolicyOnTransientError} {
		for _, kind := range []wf.NodeType{wf.NodeTypePod, wf.NodeTypeDAG, wf.NodeTypeSteps} {
			for _, phase := range []wf.NodePhase{wf.NodeFailed, wf.NodeError} {
				for _, strategy := range []wf.RetryStrategy{
					{Limit: new(intstr.FromInt(0)), Expression: "true"},
					{Limit: new(intstr.FromString("0")), Expression: "true"},
					{Limit: new(intstr.FromString("00")), Expression: "true"},
					{Expression: "false"},
					{Limit: new(intstr.FromInt(2)), Expression: " false "},
				} {
					t.Run(fmt.Sprintf("%s/%s/%s/%v/%s", policy, kind, phase, strategy.Limit, strategy.Expression), func(t *testing.T) {
						ctx := logging.TestContext(t.Context())
						cancel, controller := newController(ctx)
						defer cancel()
						woc := newWorkflowOperationCtx(ctx, wf.MustUnmarshalWorkflow(helloWorldWf), controller)
						parent := woc.initializeNode(ctx, "retry", wf.NodeTypeRetry, "", &wf.WorkflowStep{}, "", wf.NodeRunning, &wf.NodeFlag{}, true)
						child := woc.initializeNode(ctx, "retry(0)", kind, "", &wf.WorkflowStep{}, "", phase, &wf.NodeFlag{Retried: true}, true)
						child.Message, child.Outputs = "i/o timeout", &wf.Outputs{ExitCode: new("7")}
						woc.wf.Status.Nodes[child.ID] = *child
						woc.addChildNode(ctx, parent.Name, child.Name)
						updated := woc.wf.Status.Nodes[parent.ID]
						retry := strategy
						retry.RetryPolicy = policy
						got, _, err := woc.processNodeRetries(ctx, &updated, retry, &executeTemplateOpts{})
						if err != nil || got.Phase != phase || len(got.Children) != 1 {
							t.Fatal("disabled strategy must prevent native replay", got, err)
						}
					})
				}
			}
		}
	}
}
