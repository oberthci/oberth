package argojob_test

import (
	"fmt"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// A held container that ends OOMKilled/137 at hold end, after the command's own
// exit 1, keeps "exited with code 1"; the kill stays secondary evidence (#2592).
// An original exit of 137 is the command killed by that OOM, which stays the reason.
func TestHoldEndOOMKeepsTheCommandExit(t *testing.T) {
	for _, tc := range []struct {
		original int
		want     string
	}{{1, "exited with code 1"}, {137, "out of memory"}} {
		t.Run(tc.want, func(t *testing.T) {
			in := heldOOMInput(t, tc.original)
			out := project(t, in)
			checkHeldOOMReason(t, out, tc.want)
			// Pod collection keeps the decision: the saved step and node decide alone.
			in.Previous, in.PreviousNodes, in.Pods = out.Steps, out.Nodes, nil
			checkHeldOOMReason(t, project(t, in), tc.want)
			if tc.original == 1 {
				assertSecondaryOOM(t, out.Steps[0].Diagnostic)
			}
		})
	}
}

// heldOOMInput ends the hold of the shared fixture with the wrapper's receipt for
// the original exit and a container killed OOMKilled/137 when the hold ended.
func heldOOMInput(t *testing.T, original int) argojob.Projection {
	t.Helper()
	in := endedHoldInput(t, "hold released")
	n := in.Workflow.Status.Nodes["held"]
	for i, parameter := range n.Outputs.Parameters {
		body := strings.Replace(parameter.Value.String(), `"original_exit":2`, fmt.Sprintf(`"original_exit":%d`, original), 1)
		n.Outputs.Parameters[i].Value = wf.AnyStringPtr(body)
	}
	in.Workflow.Status.Nodes[n.ID] = n
	terminated := in.Pods[0].Status.ContainerStatuses[0].State.Terminated
	terminated.Reason = "OOMKilled"
	terminated.Message = fmt.Sprintf("oberth-hold: command exited %d; held for a fix until 03:51 UTC; an agent can release the hold\n", original)
	return in
}

func checkHeldOOMReason(t *testing.T, out argojob.Observation, want string) {
	t.Helper()
	step := out.Steps[0]
	if step.DisplayReason != want || out.Reason != want || step.FailureClass != stepmodel.FailureAuthor {
		t.Fatalf("held OOM reason: run %q step %q class %q, want %q", out.Reason, step.DisplayReason, step.FailureClass, want)
	}
	if out.Failure == nil || out.Failure.Class != stepmodel.FailureAuthor || out.Failure.Retry.Action != stepmodel.RetryNone {
		t.Fatal("held OOM changed the failure record", out.Failure)
	}
}

// A saved receipt only belongs to the same container. Argo can reuse the
// node ID and a container restart can even reuse the Pod UID.
func TestHoldEndOOMUsesSavedReceipt(t *testing.T) {
	for _, tc := range []struct {
		change string
		want   string
	}{
		{"same container", "exited with code 1"},
		{"container restart", "out of memory"},
		{"node restart", "out of memory"},
		{"replacement pod", "out of memory"},
	} {
		t.Run(tc.change, func(t *testing.T) {
			in := heldOOMInput(t, 1)
			pod := in.Pods[0]
			terminated := pod.Status.ContainerStatuses
			pod.Status.ContainerStatuses = nil
			in.Workflow.Status.Phase = wf.WorkflowRunning
			before := project(t, in)
			if got := before.Steps[0].DisplayReason; got != "exited with code 1" {
				t.Fatal("missing initial receipt", got)
			}
			in.Previous, in.PreviousNodes = before.Steps, before.Nodes
			pod.Status.ContainerStatuses = terminated
			terminated[0].State.Terminated.Message = ""
			n := in.Workflow.Status.Nodes["held"]
			n.Outputs = nil
			switch tc.change {
			case "container restart":
				terminated[0].RestartCount = 1
			case "node restart":
				n.FailedPodRestarts = 1
			case "replacement pod":
				pod.UID = "replacement"
			}
			in.Workflow.Status.Phase = wf.WorkflowFailed
			in.Workflow.Status.Nodes[n.ID] = n
			after := project(t, in)
			checkHeldOOMReason(t, after, tc.want)
			assertSecondaryOOM(t, after.Steps[0].Diagnostic)
			in.Previous, in.PreviousNodes, in.Pods = after.Steps, after.Nodes, nil
			n.Outputs = &wf.Outputs{ExitCode: new("137")}
			in.Workflow.Status.Nodes[n.ID] = n
			collected := project(t, in)
			checkHeldOOMReason(t, collected, tc.want)
			assertSecondaryOOM(t, collected.Steps[0].Diagnostic)
		})
	}
}
