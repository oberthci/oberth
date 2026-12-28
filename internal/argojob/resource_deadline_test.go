package argojob_test

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func schedulingDeadlineInput(message string) argojob.Projection {
	w := nativeWorkflow()
	w.Status.Phase = wf.WorkflowFailed
	n := nativeNode("one", ".build", wf.NodeFailed, 100)
	n.FinishedAt = meta.NewTime(time.Unix(700, 0))
	n.Message = "Step exceeded its deadline"
	w.Status.Nodes[n.ID] = n
	p := nativePod(w, n, 0)
	p.CreationTimestamp = meta.NewTime(time.Unix(100, 0))
	p.Status = core.PodStatus{Phase: core.PodPending, Conditions: []core.PodCondition{{Type: core.PodScheduled, Status: core.ConditionFalse, Reason: "Unschedulable", Message: message}}}
	p.Spec.Containers[0].Resources.Requests = core.ResourceList{core.ResourceCPU: resource.MustParse("3"), core.ResourceMemory: resource.MustParse("512Mi")}
	p.Spec.Containers[1].Resources.Requests = core.ResourceList{core.ResourceCPU: resource.MustParse("20m"), core.ResourceMemory: resource.MustParse("64Mi")}
	return argojob.Projection{Workflow: w, Pods: []*core.Pod{p}, Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build", Name: "build"}}}}
}

func TestSchedulingDeadlineResourceDiagnosis(t *testing.T) {
	for _, tc := range []struct{ message, reason string }{
		{"0/1 nodes are available: 1 Insufficient cpu.", "Timed out waiting for CPU"},
		{"0/1 nodes are available: 1 Insufficient memory.", "Timed out waiting for memory"},
		{"0/1 nodes are available: 1 Insufficient cpu, 1 Insufficient memory.", "Timed out waiting for CPU"},
		{"0/1 nodes are available: 1 node(s) had untolerated taint {private: value}.", "Timed out waiting for a node"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			checkSchedulingDeadlineResource(t, schedulingDeadlineInput(tc.message), tc.reason)
		})
	}
}

func checkSchedulingDeadlineResource(t *testing.T, in argojob.Projection, reason string) {
	t.Helper()
	before := in.Pods[0].DeepCopy()
	out := project(t, in)
	step := out.Steps[0]
	checkSchedulingDeadlineOutcome(t, out, reason)
	checkSchedulingDeadlineFacts(t, step, in.Pods[0].Status.Conditions[0].Message)
	if stepmodel.NativeWait(step.DisplayReason) || !reflect.DeepEqual(before, in.Pods[0]) {
		t.Fatal("deadline became a current wait or changed the Pod")
	}
	in.Previous, in.PreviousNodes, in.Pods = out.Steps, out.Nodes, nil
	retained := project(t, in)
	if !reflect.DeepEqual(step.Diagnostic, retained.Steps[0].Diagnostic) || retained.Reason != reason {
		t.Fatal("Pod collection erased terminal diagnosis", retained)
	}
}

func checkSchedulingDeadlineOutcome(t *testing.T, out argojob.Observation, reason string) {
	t.Helper()
	step := out.Steps[0]
	if out.Status != stepmodel.RunFailed || out.Reason != reason || step.Status != stepmodel.StepFailed || step.DisplayReason != reason || len(step.DisplayReason) > 40 {
		t.Fatal("scheduling deadline lost", out)
	}
	if step.FailureClass != stepmodel.FailureDeadline || out.Failure.Class != stepmodel.FailureDeadline || out.Failure.Retry.Action != stepmodel.RetryNone || out.Nodes[0].Exit != nil {
		t.Fatal("deadline changed verdict/retry/exit evidence", out.Failure, out.Nodes)
	}
}

func checkSchedulingDeadlineFacts(t *testing.T, step stepmodel.RunStep, message string) {
	t.Helper()
	if step.Detail != message || step.Diagnostic.Cause != "node_deadline" || step.Diagnostic.ResourceWait == nil || !step.Diagnostic.ResourceWait.Since.Equal(time.Unix(100, 0)) {
		t.Fatal("wait facts lost", step)
	}
}

func TestSchedulingDeadlineRequiresNeverStartedUnschedulablePod(t *testing.T) {
	started := meta.NewTime(time.Unix(101, 0))
	for _, tc := range []struct {
		name   string
		change func(*core.Pod)
	}{
		{"running", func(p *core.Pod) { p.Status.Phase = core.PodRunning }},
		{"assigned", func(p *core.Pod) { p.Spec.NodeName = "node" }},
		{"last condition scheduled", func(p *core.Pod) {
			p.Status.Conditions = append(p.Status.Conditions, core.PodCondition{Type: core.PodScheduled, Status: core.ConditionTrue})
		}},
		{"container running", func(p *core.Pod) {
			p.Status.ContainerStatuses = []core.ContainerStatus{{State: core.ContainerState{Running: &core.ContainerStateRunning{StartedAt: started}}}}
		}},
		{"terminated", func(p *core.Pod) {
			p.Status.ContainerStatuses = []core.ContainerStatus{{State: core.ContainerState{Terminated: &core.ContainerStateTerminated{StartedAt: started}}}}
		}},
		{"prior termination", func(p *core.Pod) {
			p.Status.ContainerStatuses = []core.ContainerStatus{{LastTerminationState: core.ContainerState{Terminated: &core.ContainerStateTerminated{StartedAt: started}}}}
		}},
		{"restart", func(p *core.Pod) { p.Status.ContainerStatuses = []core.ContainerStatus{{RestartCount: 1}} }},
		{"init started", func(p *core.Pod) {
			p.Status.InitContainerStatuses = []core.ContainerStatus{{State: core.ContainerState{Terminated: &core.ContainerStateTerminated{StartedAt: started}}}}
		}},
		{"sidecar started", func(p *core.Pod) {
			p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "wait", State: core.ContainerState{Running: &core.ContainerStateRunning{StartedAt: started}}}}
		}},
		{"ephemeral started", func(p *core.Pod) {
			p.Status.EphemeralContainerStatuses = []core.ContainerStatus{{State: core.ContainerState{Running: &core.ContainerStateRunning{StartedAt: started}}}}
		}},
		{"no scheduling condition", func(p *core.Pod) { p.Status.Conditions = nil }},
		{"scheduled", func(p *core.Pod) { p.Status.Conditions[0].Status = core.ConditionTrue }},
		{"other scheduler failure", func(p *core.Pod) { p.Status.Conditions[0].Reason = "SchedulingGated" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := schedulingDeadlineInput("0/1 nodes are available: 1 Insufficient cpu.")
			p := in.Pods[0]
			p.Status.Phase, p.Status.Reason = core.PodPending, "DeadlineExceeded"
			tc.change(p)
			out := project(t, in)
			if out.Steps[0].DisplayReason != "step timed out" || out.Steps[0].FailureClass != stepmodel.FailureDeadline {
				t.Fatal("execution deadline wording changed", out.Steps[0])
			}
		})
	}
	for _, phase := range []wf.NodePhase{wf.NodePending, wf.NodeRunning, wf.NodeSucceeded} {
		in := schedulingDeadlineInput("0/1 nodes are available: 1 Insufficient cpu.")
		n := in.Workflow.Status.Nodes["one"]
		n.Phase = phase
		in.Workflow.Status.Nodes[n.ID] = n
		if out := project(t, in); stepmodel.ResourceDeadline(out.Steps[0].DisplayReason) {
			t.Fatal("nonterminal deadline diagnosed", out)
		}
	}
	in := schedulingDeadlineInput("0/1 nodes are available: 1 Insufficient cpu.")
	n := in.Workflow.Status.Nodes["one"]
	n.Message = "failed for another cause"
	in.Workflow.Status.Nodes[n.ID] = n
	if out := project(t, in); stepmodel.ResourceDeadline(out.Steps[0].DisplayReason) {
		t.Fatal("unschedulable alone proved timeout", out)
	}
}

func TestSchedulingDeadlineUsesEffectivePodRequests(t *testing.T) {
	in := schedulingDeadlineInput("0/1 nodes are available: 1 Insufficient cpu.")
	p := in.Pods[0]
	p.Spec.InitContainers = []core.Container{{Name: "init", Resources: core.ResourceRequirements{Requests: core.ResourceList{core.ResourceCPU: resource.MustParse("4"), core.ResourceMemory: resource.MustParse("1Gi")}}}}
	p.Spec.Overhead = core.ResourceList{core.ResourceCPU: resource.MustParse("10m"), core.ResourceMemory: resource.MustParse("16Mi")}
	out := project(t, in)
	if d := out.Steps[0].Diagnostic; d.ResourceWait.Request != 4010 {
		t.Fatal("requests ignored init maximum/Pod overhead", d)
	}
	p.CreationTimestamp = meta.Time{}
	out = project(t, in)
	if !out.Steps[0].Diagnostic.ResourceWait.Since.IsZero() {
		t.Fatal("unknown wait became zero", out)
	}
}

func recordedUnschedulablePod(t *testing.T) core.Pod {
	t.Helper()
	raw, err := os.ReadFile("testdata/unschedulable-pod-events.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Pod    core.Pod     `json:"pod"`
		Events []core.Event `json:"events"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if fixture.Pod.Status.Conditions[0].Message != fixture.Events[0].Message || fixture.Events[0].Reason != "FailedScheduling" || fixture.Pod.Status.Conditions[0].Reason != "Unschedulable" {
		t.Fatal("fixture lost real scheduler evidence")
	}
	return fixture.Pod
}

func TestSchedulingDeadlineRecordedPodEvents(t *testing.T) {
	pod := recordedUnschedulablePod(t)
	in := schedulingDeadlineInput("")
	in.Pods[0].Status = pod.Status
	out := project(t, in)
	step := out.Steps[0]
	if step.DisplayReason != "Timed out waiting for a node" || !step.Diagnostic.ResourceWait.Since.Equal(time.Unix(100, 0)) || step.Detail != pod.Status.Conditions[0].Message {
		t.Fatal("recorded scheduler evidence lost", step)
	}
}

func TestSchedulingDeadlineTemplateTimeoutAndStop(t *testing.T) {
	in := schedulingDeadlineInput("0/1 nodes are available: 1 Insufficient cpu.")
	n := in.Workflow.Status.Nodes["one"]
	n.Message, n.Phase = "timeout", wf.NodeError
	in.Workflow.Status.Nodes[n.ID] = n
	if got := project(t, in).Steps[0]; got.DisplayReason != "Timed out waiting for CPU" {
		t.Fatal("native template timeout lost scheduling cause", got)
	}
	in.Workflow.Spec.Shutdown = wf.ShutdownStrategyStop
	n.Message = "Stopped with strategy 'Stop'"
	in.Workflow.Status.Nodes[n.ID] = n
	in.Pods[0].Status.Reason = "DeadlineExceeded"
	if got := project(t, in).Steps[0]; got.DisplayReason != "stopped" || got.FailureClass != stepmodel.FailureCancelled {
		t.Fatal("scheduling diagnosis overrode shutdown", got)
	}
}

type schedulingDeadlineCase struct {
	message, pending, ended, resource string
	request                           int64
}

func TestSchedulingDeadlineAfterPendingPodDeletion(t *testing.T) {
	for _, tc := range []schedulingDeadlineCase{
		{"Insufficient cpu", "not enough CPU on any node", "Timed out waiting for CPU", "cpu", 3020},
		{"Insufficient memory", "not enough memory on any node", "Timed out waiting for memory", "memory", 576 << 20},
		{"node(s) had untolerated taint {private: value}", "waiting for a node", "Timed out waiting for a node", "node", 0},
	} {
		t.Run(tc.resource, func(t *testing.T) { checkSchedulingDeadlineAfterDeletion(t, tc) })
	}
}

func TestSchedulingDeadlineWithoutRetainedSchedulingState(t *testing.T) {
	for _, mode := range []string{"missing", "different-node", "started", "different-source", "different-cause", "different-workflow"} {
		t.Run(mode, func(t *testing.T) {
			checkSchedulingDeadlineWithoutState(t, mode)
		})
	}
}

func checkSchedulingDeadlineAfterDeletion(t *testing.T, tc schedulingDeadlineCase) {
	t.Helper()
	in := schedulingDeadlineInput(tc.message)
	n := in.Workflow.Status.Nodes["one"]
	n.Phase, n.Message, n.FinishedAt = wf.NodePending, "", meta.Time{}
	in.Workflow.Status.Phase, in.Workflow.Status.Nodes[n.ID] = wf.WorkflowRunning, n
	pending := project(t, in)
	if pending.Steps[0].DisplayReason != tc.pending || pending.Steps[0].Diagnostic.ResourceWait == nil {
		t.Fatal("Pending scheduling observation missing", pending)
	}
	fact := pending.Steps[0].Diagnostic.ResourceWait
	if fact.Resource != tc.resource || fact.Request != tc.request {
		t.Fatal("effective Pod request lost", fact)
	}
	body, err := json.Marshal(pending.Steps)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &in.Previous); err != nil {
		t.Fatal(err)
	}
	in.PreviousNodes, in.Pods = pending.Nodes, nil
	vanished := project(t, in)
	if !reflect.DeepEqual(vanished.Steps[0].Diagnostic, pending.Steps[0].Diagnostic) {
		t.Fatal("Pod deletion before Workflow update erased the Pending fact", vanished.Steps)
	}
	in.Previous, in.PreviousNodes = vanished.Steps, vanished.Nodes
	n.Phase, n.Message, n.FinishedAt = wf.NodeFailed, "Step exceeded its deadline", meta.NewTime(time.Unix(700, 0))
	in.Workflow.Status.Phase, in.Workflow.Status.Nodes[n.ID] = wf.WorkflowFailed, n
	ended := project(t, in)
	checkSchedulingDeadlineOutcome(t, ended, tc.ended)
	requireSchedulingFactRetained(t, ended.Steps[0], pending.Steps[0], n)
	in.Previous, in.PreviousNodes = ended.Steps, ended.Nodes
	if again := project(t, in); !reflect.DeepEqual(ended.Steps, again.Steps) {
		t.Fatal("terminal re-observation changed facts", again.Steps)
	}
}

func requireSchedulingFactRetained(t *testing.T, ended, pending stepmodel.RunStep, n wf.NodeStatus) {
	t.Helper()
	d := ended.Diagnostic
	if d.Source != "pod" || d.Cause != "node_deadline" || !reflect.DeepEqual(d.ResourceWait, pending.Diagnostic.ResourceWait) {
		t.Fatal("deleted Pending Pod lost or changed its durable facts", d)
	}
	if !reflect.DeepEqual(d.TransitionAt, &n.FinishedAt.Time) || d.NativeUID != pending.Diagnostic.NativeUID {
		t.Fatal("terminal native identity/time lost", d)
	}
}

func TestSchedulingDeadlinePodReasonAloneKeepsExecutionWording(t *testing.T) {
	in := schedulingDeadlineInput("Insufficient cpu")
	in.Pods[0].Status.Phase, in.Pods[0].Status.Reason = core.PodFailed, "DeadlineExceeded"
	n := in.Workflow.Status.Nodes["one"]
	n.Message = "Pod was active on the node longer than the specified deadline"
	in.Workflow.Status.Nodes[n.ID] = n
	got := project(t, in).Steps[0]
	if got.DisplayReason != "step timed out" || got.FailureClass != stepmodel.FailureDeadline || got.Diagnostic.Cause != "deadline" {
		t.Fatal("kubelet deadline became an unassigned scheduling timeout", got)
	}
}

func checkSchedulingDeadlineWithoutState(t *testing.T, mode string) {
	t.Helper()
	in := schedulingDeadlineInput("Insufficient cpu")
	n := in.Workflow.Status.Nodes["one"]
	n.Phase, n.Message, n.FinishedAt = wf.NodePending, "", meta.Time{}
	in.Workflow.Status.Nodes[n.ID] = n
	previous := project(t, in)
	switch mode {
	case "missing":
		previous.Steps = nil
	case "different-node":
		previous.Steps[0].Attempts[0].NodeID = "other"
		previous.Nodes[0].NodeID = "other"
		n.StartedAt = meta.NewTime(time.Unix(200, 0))
	case "started":
		previous.Steps[0].Status = stepmodel.StepRunning
	case "different-source":
		previous.Steps[0].Diagnostic.Source = "node"
	case "different-cause":
		previous.Steps[0].Diagnostic.Cause = "startup"
	case "different-workflow":
		previous.Steps[0].Diagnostic.WorkflowUID = "other-workflow"
	}
	n.Phase, n.Message, n.FinishedAt = wf.NodeFailed, "Step exceeded its deadline", meta.NewTime(time.Unix(700, 0))
	in.Workflow.Status.Nodes[n.ID] = n
	in.Previous, in.PreviousNodes, in.Pods = previous.Steps, previous.Nodes, nil
	got := project(t, in).Steps[0]
	if mode == "started" {
		requireCollectedExecutionFailure(t, got)
		return
	}
	requireDeadlineWithoutSchedulingState(t, got)
}

func requireDeadlineWithoutSchedulingState(t *testing.T, got stepmodel.RunStep) {
	t.Helper()
	if got.DisplayReason != "step timed out" || got.FailureClass != stepmodel.FailureDeadline || got.Diagnostic.Cause != "deadline" || got.Diagnostic.Source != "node" || got.Diagnostic.ResourceWait != nil {
		t.Fatal("deadline without scheduling proof was mislabelled", got)
	}
}

func TestSchedulingDeadlinePreservesLiveContainerFailure(t *testing.T) {
	in := schedulingDeadlineInput("Insufficient cpu")
	pod := in.Pods[0]
	pod.Status.Phase, pod.Status.Reason = core.PodFailed, ""
	pod.Spec.NodeName = "node"
	pod.Status.Conditions = []core.PodCondition{{Type: core.PodScheduled, Status: core.ConditionTrue}}
	pod.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{StartedAt: meta.NewTime(time.Unix(101, 0)), ExitCode: 137, Reason: "OOMKilled"}}}}
	out := project(t, in)
	if step := out.Steps[0]; step.DisplayReason != "out of memory" || step.FailureClass != stepmodel.FailureAuthor || step.Diagnostic.Cause != "oom" {
		t.Fatal("workflow deadline erased live container failure evidence", step)
	}
}
