package argojob_test

import (
	"encoding/json"
	"os"
	"reflect"
	"strconv"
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
		{"0/1 nodes are available: 1 node(s) had untolerated taint {private: value}.", "Timed out waiting for node"},
	} {
		for _, podDeadline := range []bool{false, true} {
			t.Run(tc.reason+strconv.FormatBool(podDeadline), func(t *testing.T) {
				in := schedulingDeadlineInput(tc.message)
				if podDeadline {
					in.Pods[0].Status.Phase, in.Pods[0].Status.Reason = core.PodFailed, "DeadlineExceeded"
					n := in.Workflow.Status.Nodes["one"]
					n.Message = "Pod was active on the node longer than the specified deadline"
					in.Workflow.Status.Nodes[n.ID] = n
				}
				checkSchedulingDeadlineResource(t, in, tc.reason)
			})
		}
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
	if step.Detail != message || step.Diagnostic.Cause != "node_deadline" || *step.Diagnostic.WaitSeconds != 600 || step.Diagnostic.CPURequest != "3020m" || step.Diagnostic.MemoryRequest != "576Mi" {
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
			p.Status.Phase, p.Status.Reason = core.PodFailed, "DeadlineExceeded"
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
	if d := out.Steps[0].Diagnostic; d.CPURequest != "4010m" || d.MemoryRequest != "1040Mi" {
		t.Fatal("requests ignored init maximum/Pod overhead", d)
	}
	p.CreationTimestamp = meta.Time{}
	out = project(t, in)
	if out.Steps[0].Diagnostic.WaitSeconds != nil {
		t.Fatal("unknown wait became zero", out)
	}
}

func TestSchedulingDeadlineRecordedPodEvents(t *testing.T) {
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
	in := schedulingDeadlineInput("")
	in.Pods[0].Status = *fixture.Pod.Status.DeepCopy()
	out := project(t, in)
	step := out.Steps[0]
	if step.DisplayReason != "Timed out waiting for node" || *step.Diagnostic.WaitSeconds != 600 || step.Detail != fixture.Events[0].Message {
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
