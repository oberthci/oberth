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

func TestOberthErrorRetryDAGReplaysFailedChild(t *testing.T) {
	ctx := logging.TestContext(t.Context())
	cancel, controller := newController(ctx)
	defer cancel()
	w := wf.MustUnmarshalWorkflow(helloWorldWf)
	woc := newWorkflowOperationCtx(ctx, w, controller)
	parent := woc.initializeNode(ctx, "retry", wf.NodeTypeRetry, "", &wf.WorkflowStep{}, "", wf.NodeRunning, &wf.NodeFlag{}, true)
	group := woc.initializeNode(ctx, "retry(0)", wf.NodeTypeDAG, "", &wf.WorkflowStep{}, "", wf.NodeRunning, &wf.NodeFlag{Retried: true}, true)
	tasks := []wf.DAGTask{{Name: "released"}, {Name: "infrastructure"}}
	dag := dagContext{boundaryID: group.ID, boundaryName: group.Name, tasks: tasks, wf: woc.wf,
		tmpl: &wf.Template{DAG: &wf.DAGTemplate{FailFast: new(false), Tasks: tasks}}}
	for i, phase := range []wf.NodePhase{wf.NodeFailed, wf.NodeError} {
		child := woc.initializeNode(ctx, dag.taskNodeName(tasks[i].Name), wf.NodeTypePod, "", &wf.WorkflowStep{}, group.ID, phase, &wf.NodeFlag{}, true)
		child.Outputs = &wf.Outputs{ExitCode: new("7")}
		woc.wf.Status.Nodes[child.ID] = *child
		woc.addChildNode(ctx, group.Name, child.Name)
	}
	phase, err := dag.assessDAGPhase(ctx, []string{"released", "infrastructure"}, woc.wf.Status.Nodes, false)
	if err != nil || phase != wf.NodeError {
		t.Fatal("failed exit plus infrastructure error must make DAG Error", phase, err)
	}
	woc.markNodePhase(ctx, group.Name, phase)
	woc.addChildNode(ctx, parent.Name, group.Name)
	updated := woc.wf.Status.Nodes[parent.ID]
	retry := wf.RetryStrategy{Limit: new(intstr.FromInt(2)), RetryPolicy: wf.RetryPolicyOnError}
	got, _, err := woc.processNodeRetries(ctx, &updated, retry, &executeTemplateOpts{})
	if err != nil || got.Phase != wf.NodeRunning {
		t.Fatal("OnError group must retry, replaying the released failed child", got, err)
	}
}
