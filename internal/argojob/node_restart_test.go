package argojob_test

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

func TestNodeLostContainerRequiresNativeUnknown255(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		exit         int32
		class        stepmodel.FailureClass
		retry        stepmodel.RetryAction
	}{
		{"node restart", "Unknown", 255, stepmodel.FailureInfrastructure, stepmodel.RetryRerun},
		{"command exit", "Error", 255, stepmodel.FailureAuthor, stepmodel.RetryNone},
		{"missing reason", "", 255, stepmodel.FailureAuthor, stepmodel.RetryNone},
		{"different exit", "Unknown", 7, stepmodel.FailureAuthor, stepmodel.RetryNone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := nativeWorkflow()
			w.Status.Phase = wf.WorkflowFailed
			n := nativeNode("one", ".build", wf.NodeFailed, 1)
			w.Status.Nodes[n.ID] = n
			p := nativePod(w, n, tc.exit)
			p.Status.ContainerStatuses[0].State.Terminated.Reason = tc.reason
			p.Status.ContainerStatuses[0].State.Terminated.Message = "Unknown: container lost after restart"
			in := argojob.Projection{Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build"}}}, Workflow: w, Pods: []*core.Pod{p}}
			out := project(t, in)
			if out.Failure == nil || out.Failure.Class != tc.class || out.Failure.Retry.Action != tc.retry || out.Nodes[0].Exit == nil || *out.Nodes[0].Exit != int(tc.exit) {
				t.Fatalf("native attribution or exit lost: failure=%+v nodes=%+v", out.Failure, out.Nodes)
			}
		})
	}
}

func TestHeldNodeRestartKeepsInfrastructureAndNativeExit(t *testing.T) {
	in := endedHoldInput(t, "interrupted")
	x := in.Pods[0].Status.ContainerStatuses[0].State.Terminated
	x.Reason, x.ExitCode = "Unknown", 255
	out := project(t, in)
	if out.Failure == nil || out.Failure.Class != stepmodel.FailureInfrastructure || out.Failure.Retry.Action != stepmodel.RetryRerun || out.Nodes[0].Exit == nil || *out.Nodes[0].Exit != 255 {
		t.Fatalf("hold receipt replaced native infrastructure failure: %+v %+v", out.Failure, out.Nodes)
	}
	checkHoldEndingEvidence(t, out, "interrupted")
}

func TestNodeLostContainerNativeRoles(t *testing.T) {
	for _, role := range []string{"main", "authored-init", "init-artifact-oberth", "wait"} {
		t.Run(role, func(t *testing.T) {
			w := nativeWorkflow()
			w.Status.Phase = wf.WorkflowFailed
			n := nativeNode("one", ".build", wf.NodeFailed, 1)
			w.Status.Nodes[n.ID] = n
			p := nativePod(w, n, 0)
			lost := core.ContainerStatus{Name: role, State: core.ContainerState{Terminated: &core.ContainerStateTerminated{Reason: "Unknown", ExitCode: 255}}}
			switch role {
			case "main":
				p.Status.ContainerStatuses = []core.ContainerStatus{lost}
			case "wait":
				p.Status.ContainerStatuses = append(p.Status.ContainerStatuses, lost)
			default:
				p.Status.InitContainerStatuses = []core.ContainerStatus{lost}
			}
			out := project(t, argojob.Projection{Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build"}}}, Workflow: w, Pods: []*core.Pod{p}})
			if out.Failure == nil || out.Failure.Class != stepmodel.FailureInfrastructure || out.Failure.Retry.Action != stepmodel.RetryRerun {
				t.Fatalf("lost %s blamed on author: %+v", role, out.Failure)
			}
		})
	}
}

func TestHeldNodeRestartRefinesEarlierReceiptAndSurvivesCollection(t *testing.T) {
	in := endedHoldInput(t, "interrupted")
	pod := in.Pods[0]
	pod.Status.ContainerStatuses = nil
	before := project(t, in)
	if before.Failure.Class != stepmodel.FailureAuthor {
		t.Fatal("missing provisional command failure", before.Failure)
	}
	in.Previous, in.PreviousNodes = before.Steps, before.Nodes
	pod.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{Reason: "Unknown", ExitCode: 255}}}}
	out := project(t, in)
	if out.Failure.Class != stepmodel.FailureInfrastructure || out.Failure.Retry.Action != stepmodel.RetryRerun {
		t.Fatal("earlier command receipt hid native loss", out.Failure)
	}
	in.Previous, in.PreviousNodes, in.Pods = out.Steps, out.Nodes, nil
	collected := project(t, in)
	if collected.Failure.Class != stepmodel.FailureInfrastructure || collected.Failure.Retry.Action != stepmodel.RetryRerun || collected.Nodes[0].Exit == nil || *collected.Nodes[0].Exit != 255 {
		t.Fatal("collection lost native failure or exit", collected.Failure, collected.Nodes)
	}
}

func TestHeldNodeRestartPersistsThroughServerRestart(t *testing.T) {
	f := newHeldDeathFixture(t)
	f.n.Phase, f.n.Outputs, f.w.Status.Phase = wf.NodeFailed, f.receipt, wf.WorkflowFailed
	f.w.Status.Nodes[f.n.ID] = f.n
	f.pod.Status.Phase = core.PodFailed
	f.pod.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{Reason: "Unknown", ExitCode: 255}}
	f.e.ProcessForTest(t.Context(), f.w.Name)
	f.reopen(t)
	r, err := f.s.Run(t.Context(), f.b.RunID)
	compositionOK(t, err)
	if f.finished != 1 || r.Status != stepmodel.RunFailed || r.Failure == nil || r.Failure.Class != stepmodel.FailureInfrastructure || r.Failure.Retry.Action != stepmodel.RetryRerun {
		t.Fatalf("restart lost durable infrastructure failure: callbacks=%d run=%+v", f.finished, r.RunSummary)
	}
	steps, err := f.s.Steps(t.Context(), f.b.RunID)
	compositionOK(t, err)
	assertOriginalHeldFailure(t, steps[0].Diagnostic)
	nodes, err := f.s.Nodes(t.Context(), f.b.RunID)
	compositionOK(t, err)
	if len(nodes) != 1 || nodes[0].Exit == nil || *nodes[0].Exit != 255 {
		t.Fatal("restart lost native exit", nodes)
	}
}
