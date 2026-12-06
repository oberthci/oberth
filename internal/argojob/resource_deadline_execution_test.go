package argojob_test

import (
	"reflect"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestSchedulingDeadlinePreservesExecutionAfterPodDeletion(t *testing.T) {
	for _, phase := range []wf.NodePhase{wf.NodeRunning, wf.NodeFailed} {
		for _, host := range []string{"", "node"} {
			t.Run(string(phase)+"/"+host, func(t *testing.T) {
				in := schedulingDeadlineInput("")
				n := in.Workflow.Status.Nodes["one"]
				n.Phase, n.HostNodeName, n.Message, n.FinishedAt = phase, host, "", meta.Time{}
				in.Workflow.Status.Phase = wf.WorkflowPhase(phase)
				pod := in.Pods[0]
				pod.Spec.NodeName = "node"
				pod.Status = core.PodStatus{Phase: core.PodRunning}
				if phase == wf.NodeFailed {
					n.Message, n.FinishedAt = "Step exceeded its deadline", meta.NewTime(time.Unix(700, 0))
					pod.Status.Phase, pod.Status.Reason = core.PodFailed, "DeadlineExceeded"
					pod.Status.Message = "Pod was active on the node longer than the specified deadline"
				}
				in.Workflow.Status.Nodes[n.ID] = n
				observed := project(t, in)
				in.Previous, in.PreviousNodes, in.Pods = observed.Steps, observed.Nodes, nil
				n.Phase, n.Message, n.FinishedAt = wf.NodeFailed, "Step exceeded its deadline", meta.NewTime(time.Unix(700, 0))
				in.Workflow.Status.Phase = wf.WorkflowFailed
				in.Workflow.Status.Nodes[n.ID] = n
				got := project(t, in).Steps[0]
				if phase == wf.NodeFailed {
					old := observed.Steps[0]
					if got.DisplayReason != "step timed out" || got.FailureClass != stepmodel.FailureDeadline || got.Detail != old.Detail || !reflect.DeepEqual(got.Diagnostic, old.Diagnostic) || got.Diagnostic.NativeUID == "" {
						t.Fatal("Pod collection replaced execution timeout evidence", got, old)
					}
				} else {
					requireCollectedExecutionFailure(t, got)
				}
			})
		}
	}
}

func TestSchedulingDeadlineHostAssignmentWithoutPreviousPod(t *testing.T) {
	in := schedulingDeadlineInput("")
	n := in.Workflow.Status.Nodes["one"]
	n.HostNodeName = "node"
	in.Workflow.Status.Nodes[n.ID], in.Pods = n, nil
	requireCollectedExecutionFailure(t, project(t, in).Steps[0])
}

func requireCollectedExecutionFailure(t *testing.T, got stepmodel.RunStep) {
	t.Helper()
	if got.DisplayReason != "step failed" || got.FailureClass != stepmodel.FailureUnknown || got.Diagnostic.Source != "node" || got.Diagnostic.Cause != "" || got.Diagnostic.ResourceWait != nil {
		t.Fatal("executed step became an unavailable scheduling timeout", got)
	}
}
