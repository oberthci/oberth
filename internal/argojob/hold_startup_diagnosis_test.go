package argojob_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

func TestHeldNativeExitRefinesStartupInfrastructure(t *testing.T) {
	for _, tc := range []struct {
		reason  string
		exit    int32
		display string
	}{{"Error", 255, "exited with code 2"}, {"OOMKilled", 137, "exited with code 2"}} {
		t.Run(tc.reason, func(t *testing.T) {
			in := endedHoldInput(t, "interrupted")
			pod := in.Pods[0]
			node := in.Workflow.Status.Nodes["held"]
			receipt := node.Outputs
			node.Outputs = nil
			in.Workflow.Status.Nodes[node.ID] = node
			pod.Status.ContainerStatuses[0].State = core.ContainerState{Waiting: &core.ContainerStateWaiting{Reason: "PodInitializing"}}
			before := project(t, in)
			if before.Steps[0].FailureClass != stepmodel.FailureInfrastructure {
				t.Fatal("missing provisional startup diagnosis", before.Steps[0])
			}
			in.Previous, in.PreviousNodes = before.Steps, before.Nodes
			node.Outputs = receipt
			in.Workflow.Status.Nodes[node.ID] = node
			received := project(t, in)
			checkStartupHoldFailure(t, received, "exited with code 2")
			in.Previous, in.PreviousNodes = received.Steps, received.Nodes
			pod.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{Reason: tc.reason, ExitCode: tc.exit}}
			after := project(t, in)
			checkStartupHoldFailure(t, after, tc.display)
			if after.Nodes[0].Exit == nil || *after.Nodes[0].Exit != int(tc.exit) {
				t.Fatal("native failure or exit lost", after.Steps[0], after.Nodes[0])
			}
			in.Previous, in.PreviousNodes, in.Pods = after.Steps, after.Nodes, nil
			collected := project(t, in)
			checkStartupHoldFailure(t, collected, tc.display)
		})
	}
}

func checkStartupHoldFailure(t *testing.T, out argojob.Observation, reason string) {
	t.Helper()
	if out.Failure == nil || out.Failure.Class != stepmodel.FailureAuthor || out.Failure.Retry.Action != stepmodel.RetryNone || out.Steps[0].Status != stepmodel.StepFailed || out.Steps[0].DisplayReason != reason {
		t.Fatalf("command failure kept startup attribution: failure=%+v step=%+v", out.Failure, out.Steps[0])
	}
	assertOriginalHeldFailure(t, out.Steps[0].Diagnostic)
}
