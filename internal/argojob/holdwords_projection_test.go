package argojob_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

func TestEndedHoldKeepsCommandFailure(t *testing.T) {
	for _, ending := range []string{"workflow deadline", "hold expired", "hold released", "cancelled"} {
		t.Run(ending, func(t *testing.T) {
			in := endedHoldInput(t, ending)
			out := project(t, in)
			checkHeldCommandFailure(t, out, ending)
			got := out.Steps[0]
			// Native output remains authoritative after Pod collection, with its stored binding.
			in.Previous, in.PreviousNodes, in.Pods = out.Steps, out.Nodes, nil
			after := project(t, in).Steps[0]
			if after.DisplayReason != got.DisplayReason || after.FailureClass != got.FailureClass || after.Detail != got.Detail {
				t.Error("Pod collection changed held failure", after, got)
			}
		})
	}
}

func TestLateHoldReceiptKeepsCommandFailure(t *testing.T) {
	for _, ending := range []string{"workflow deadline", "hold expired", "hold released", "cancelled"} {
		t.Run(ending, func(t *testing.T) {
			in := endedHoldInput(t, ending)
			n := in.Workflow.Status.Nodes["held"]
			receipt := n.Outputs
			n.Outputs = nil
			in.Workflow.Status.Nodes[n.ID] = n
			in.Workflow.Status.Phase = wf.WorkflowRunning
			before := project(t, in)
			if ending == "workflow deadline" && (before.Steps[0].DisplayReason != "step timed out" || before.Steps[0].FailureClass != stepmodel.FailureDeadline) {
				t.Fatal("missing provisional deadline diagnosis", before.Steps[0])
			}
			in.Previous, in.PreviousNodes = before.Steps, before.Nodes
			n.Outputs = receipt
			in.Workflow.Status.Nodes[n.ID] = n
			in.Workflow.Status.Phase = wf.WorkflowFailed
			after := project(t, in)
			checkHeldCommandFailure(t, after, ending)
			// Later collection must retain both the command and its hold ending,
			// even when neither the Pod nor the output is present in the snapshot.
			in.Previous, in.PreviousNodes, in.Pods = after.Steps, after.Nodes, nil
			n.Outputs = nil
			in.Workflow.Status.Nodes[n.ID] = n
			collected := project(t, in)
			checkHeldCommandFailure(t, collected, ending)
		})
	}
}

func TestLateHoldReceiptAfterPodCollection(t *testing.T) {
	in := endedHoldInput(t, "workflow deadline")
	n := in.Workflow.Status.Nodes["held"]
	receipt := n.Outputs
	n.Outputs = nil
	in.Workflow.Status.Nodes[n.ID] = n
	before := project(t, in)
	if before.Steps[0].DisplayReason != "step timed out" {
		t.Fatal("missing provisional deadline", before.Steps[0])
	}
	podUID := string(in.Pods[0].UID)
	in.Previous, in.PreviousNodes, in.Pods = before.Steps, before.Nodes, nil
	n.Outputs = receipt
	in.Workflow.Status.Nodes[n.ID] = n
	after := project(t, in)
	checkHeldCommandFailure(t, after, "workflow deadline")
	if after.Steps[0].Diagnostic.NativeUID != podUID {
		t.Fatal("late receipt lost its physical Pod identity", after.Steps[0].Diagnostic)
	}
}

func TestHeldCommandFailureDoesNotCrossRetry(t *testing.T) {
	for _, exit := range []int{0, 9} {
		t.Run(fmt.Sprint(exit), func(t *testing.T) {
			in := endedHoldInput(t, "workflow deadline")
			before := project(t, in)
			checkHeldCommandFailure(t, before, "workflow deadline")
			in.Previous, in.PreviousNodes = before.Steps, before.Nodes
			n := in.Workflow.Status.Nodes["held"]
			n.ID, n.Message, n.Outputs = "retry", "", &wf.Outputs{ExitCode: new(fmt.Sprint(exit))}
			n.StartedAt.Time = n.FinishedAt.Add(time.Second)
			n.FinishedAt.Time = n.StartedAt.Add(time.Second)
			if exit == 0 {
				n.Phase, in.Workflow.Status.Phase = wf.NodeSucceeded, wf.WorkflowSucceeded
			}
			in.Workflow.Status.Nodes = wf.Nodes{n.ID: n}
			in.Pods = []*core.Pod{nativePod(in.Workflow, n, int32(exit))}
			after := project(t, in)
			got := after.Steps[0]
			want := fmt.Sprintf("exited with code %d", exit)
			if exit == 0 {
				want = "passed"
			}
			if got.AttemptCount != 2 || got.DisplayReason != want || strings.Contains(got.Detail, "hold ended:") {
				t.Fatal("hold diagnosis crossed retry", got)
			}
			for _, fact := range got.Diagnostic.FailureFacts {
				if fact.IsHoldEnding() {
					t.Fatal("hold fact crossed retry", fact)
				}
			}
		})
	}
}

func endedHoldInput(t *testing.T, ending string) argojob.Projection {
	t.Helper()
	c, workflows, pods, b := inspectFixture(t)
	w, p := workflows.Object, pods.Object
	n := w.Status.Nodes["held"]
	n.Phase = wf.NodeFailed
	w.Status.Phase = wf.WorkflowFailed
	reason := ending
	switch ending {
	case "workflow deadline":
		p.Status.Reason, n.Message, reason = "DeadlineExceeded", "Step exceeded its deadline", "signal: terminated"
		w.Spec.ActiveDeadlineSeconds = new(int64(1))
		w.Status.StartedAt = n.StartedAt
		n.FinishedAt.Time = n.StartedAt.Add(time.Second)
	case "cancelled":
		w.Spec.Shutdown, n.Message, reason = wf.ShutdownStrategyTerminate, "Stopped with strategy 'Terminate'", "context canceled"
	}
	n.Outputs = &wf.Outputs{}
	for _, parameter := range w.Spec.Templates[0].Outputs.Parameters {
		if parameter.ValueFrom != nil && strings.HasSuffix(parameter.ValueFrom.Path, "/result.json") {
			body := fmt.Sprintf(`{"pod_uid":%q,"generation":1,"original_exit":2,"reason":%q}`, string(p.UID), reason)
			n.Outputs.Parameters = append(n.Outputs.Parameters, wf.Parameter{Name: parameter.Name, Value: wf.AnyStringPtr(body)})
		}
	}
	w.Status.Nodes[n.ID] = n
	p.Status.Phase = core.PodFailed
	p.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 137}}
	run, err := c.Runs.Run(t.Context(), b.RunID)
	compositionOK(t, err)
	in := argojob.Projection{Plan: run.Admission.Plan, Workflow: w, Pods: []*core.Pod{p}}
	return in
}

func checkHeldCommandFailure(t *testing.T, out argojob.Observation, ending string) {
	t.Helper()
	got := out.Steps[0]
	if ending == "workflow deadline" {
		ending = "native deadline"
	}
	if got.DisplayReason != "exited with code 2" || got.FailureClass != stepmodel.FailureAuthor || !strings.Contains(got.Detail, "hold ended: "+ending) {
		t.Errorf("hold erased failure: %+v / %+v", got, out.Nodes)
	}
	if ending != "cancelled" && (out.Reason != "exited with code 2" || out.Failure == nil || out.Failure.Class != stepmodel.FailureAuthor) {
		t.Errorf("run lost failure: %+v", out)
	}
	if ending != "native deadline" && (out.Nodes[0].Exit == nil || *out.Nodes[0].Exit != 137) {
		t.Error("hold receipt replaced native exit", out.Nodes)
	}
	checkHoldEndingEvidence(t, out, ending)
}

func checkHoldEndingEvidence(t *testing.T, out argojob.Observation, ending string) {
	t.Helper()
	got := out.Steps[0]
	if got.Diagnostic == nil {
		t.Fatal("missing held command diagnostic")
	}
	found := false
	for _, fact := range got.Diagnostic.FailureFacts {
		if fact.IsHoldEnding() {
			found = true
			if fact.Reason != ending || fact.ExitCode == nil || *fact.ExitCode != 2 {
				t.Errorf("wrong hold ending: %+v", fact)
			}
		}
	}
	if !found || !strings.Contains(out.Nodes[0].Message, "hold ended: "+ending) {
		t.Error("hold ending missing from retained evidence", got.Diagnostic, out.Nodes[0])
	}
}

func TestEndedHoldRejectsUnboundFailure(t *testing.T) {
	for _, kind := range []string{"uid", "restart", "not armed", "invalid exit", "passed"} {
		t.Run(kind, func(t *testing.T) {
			c, workflows, pods, b := inspectFixture(t)
			w, p := workflows.Object, pods.Object
			n := w.Status.Nodes["held"]
			n.Phase, w.Status.Phase = wf.NodeFailed, wf.WorkflowFailed
			p.Status.Reason, p.Status.Phase = "DeadlineExceeded", core.PodFailed
			result := map[string]any{"pod_uid": string(p.UID), "generation": 1, "original_exit": 2}
			switch kind {
			case "uid":
				result["pod_uid"] = "other"
			case "restart":
				p.Status.ContainerStatuses[0].RestartCount = 1
			case "not armed":
				w.Spec.Templates[0].Container.Command = []string{"false"}
			case "invalid exit":
				result["original_exit"] = 256
			case "passed":
				result["outcome"] = "passed"
				result["result"] = map[string]any{"generation": 1, "operation_id": "fixed", "outcome": "passed", "exit_code": 0}
			}
			body, err := json.Marshal(result)
			compositionOK(t, err)
			n.Outputs = &wf.Outputs{}
			for _, parameter := range w.Spec.Templates[0].Outputs.Parameters {
				if parameter.ValueFrom != nil && strings.HasSuffix(parameter.ValueFrom.Path, "/result.json") {
					n.Outputs.Parameters = append(n.Outputs.Parameters, wf.Parameter{Name: parameter.Name, Value: wf.AnyStringPtr(string(body))})
				}
			}
			w.Status.Nodes[n.ID] = n
			run, err := c.Runs.Run(t.Context(), b.RunID)
			compositionOK(t, err)
			out := project(t, argojob.Projection{Plan: run.Admission.Plan, Workflow: w, Pods: []*core.Pod{p}})
			if out.Steps[0].DisplayReason != "step timed out" || out.Steps[0].FailureClass != stepmodel.FailureDeadline {
				t.Fatal("unbound hold output changed deadline", out.Steps[0])
			}
		})
	}
}
