package argojob_test

import (
	"encoding/json"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	core "k8s.io/api/core/v1"
)

func savedFailureEvidence(t *testing.T, value any) string {
	t.Helper()
	body, err := json.Marshal(value)
	compositionOK(t, err)
	var object map[string]any
	compositionOK(t, json.Unmarshal(body, &object))
	text, _ := object["failure_evidence"].(string)
	return text
}

func TestFailureEvidenceCapturesRawCauseBeforeExpiry(t *testing.T) {
	for _, oom := range []bool{false, true} {
		t.Run(map[bool]string{false: "refused", true: "oom"}[oom], func(t *testing.T) {
			w := nativeWorkflow()
			n := nativeNode("one", ".build", wf.NodeError, 1)
			n.Message = `pods "build" is forbidden: admission policy requires resource limits; token=do-not-retain`
			w.Status.Phase, w.Status.Nodes = wf.WorkflowFailed, wf.Nodes{n.ID: n}
			in := argojob.Projection{Workflow: w, Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build"}}}}
			want := "admission policy requires resource limits"
			if oom {
				n.Phase, n.Message = wf.NodeFailed, "command failed"
				w.Status.Nodes[n.ID] = n
				p := nativePod(w, n, 137)
				p.Status.ContainerStatuses[0].State.Terminated.Reason = "OOMKilled"
				p.Status.ContainerStatuses[0].State.Terminated.Message = "memory cgroup exceeded; password=do-not-retain"
				in.Pods = []*core.Pod{p}
				want = "OOMKilled"
			}
			first := project(t, in)
			evidence := savedFailureEvidence(t, first.Steps[0].Diagnostic)
			if !strings.Contains(evidence, want) || strings.Contains(evidence, "do-not-retain") {
				t.Fatalf("cause missing or secret retained: %q", evidence)
			}
			in.Pods, in.Previous, in.PreviousNodes = nil, first.Steps, first.Nodes
			n.Message = ""
			w.Status.Nodes[n.ID] = n
			next := project(t, in)
			if got := savedFailureEvidence(t, next.Steps[0].Diagnostic); !strings.Contains(got, want) {
				t.Fatalf("expiry/GC erased cause: %q", got)
			}
		})
	}
}

func TestFailureEvidenceScopesEventsAndNodeConditions(t *testing.T) {
	w := nativeWorkflow()
	n := nativeNode("one", ".build", wf.NodeFailed, 1)
	w.Status.Phase, w.Status.Nodes = wf.WorkflowFailed, wf.Nodes{n.ID: n}
	p := nativePod(w, n, 137)
	p.Spec.NodeName, p.Status.Reason = "assigned", "Evicted"
	events := []core.Event{
		failureEvent("Pod", p, "Evicted", "pod-specific explanation"),
		failureEvent("Pod", &meta.ObjectMeta{Namespace: p.Namespace, UID: "old-pod"}, "Foreign", "FOREIGN-EVIDENCE"),
		failureEvent("Pod", &meta.ObjectMeta{Namespace: "other", UID: p.UID}, "WrongNamespace", "FOREIGN-EVIDENCE"),
		failureEvent("Workflow", w, "Failed", "workflow-specific explanation"),
	}
	nodes := []*core.Node{{ObjectMeta: meta.ObjectMeta{Name: "assigned"}, Status: core.NodeStatus{Conditions: []core.NodeCondition{
		{Type: core.NodeMemoryPressure, Status: core.ConditionTrue, LastTransitionTime: meta.NewTime(n.FinishedAt.Add(-time.Second)), Reason: "KubeletHasInsufficientMemory", Message: "available memory below threshold; token=private-value"},
	}}}, {ObjectMeta: meta.ObjectMeta{Name: "foreign"}, Status: core.NodeStatus{Conditions: []core.NodeCondition{{Type: core.NodeMemoryPressure, Status: core.ConditionTrue, Message: "FOREIGN-EVIDENCE"}}}}}
	out := project(t, argojob.Projection{Workflow: w, Pods: []*core.Pod{p}, Nodes: nodes, Events: events, Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build"}}}})
	evidence := out.Steps[0].Diagnostic.Evidence
	for _, want := range []string{"pod-specific explanation", "workflow-specific explanation", "KubeletHasInsufficientMemory", "available memory below threshold"} {
		if !strings.Contains(evidence, want) {
			t.Fatalf("missing %q: %s", want, evidence)
		}
	}
	if strings.Contains(evidence, "FOREIGN-EVIDENCE") || strings.Contains(evidence, "private-value") {
		t.Fatal(evidence)
	}
}

func TestFailureEvidenceCapturesWorkflowRejectionWithoutPod(t *testing.T) {
	w := nativeWorkflow()
	w.Status.Phase, w.Status.Message = wf.WorkflowError, `pods cannot be created: admission denied; password="private-value"`
	out := project(t, argojob.Projection{Workflow: w, Events: []core.Event{failureEvent("Workflow", w, "FailedCreate", "policy requires resources")}})
	if out.Diagnostic == nil || !strings.Contains(out.Diagnostic.Evidence, "admission denied") || !strings.Contains(out.Diagnostic.Evidence, "FailedCreate") || strings.Contains(out.Detail, "private-value") {
		t.Fatalf("workflow-only refusal lost evidence: %+v", out)
	}
}

func TestFailureEvidenceFreezesSourcesWithinOneAttempt(t *testing.T) {
	w := nativeWorkflow()
	n := nativeNode("one", ".build", wf.NodeError, 1)
	n.Message = "initial policy rejection"
	w.Status.Phase, w.Status.Nodes = wf.WorkflowFailed, wf.Nodes{n.ID: n}
	in := argojob.Projection{Workflow: w, Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build"}}}}
	first := project(t, in)
	in.Previous, in.PreviousNodes = first.Steps, first.Nodes
	n.Message = "changed native text"
	w.Status.Nodes[n.ID] = n
	next := project(t, in)
	if next.Steps[0].Diagnostic.Evidence != first.Steps[0].Diagnostic.Evidence {
		t.Fatal("raw churn replaced the captured cause")
	}
	n.ID, n.Name = "two", w.Name+".build"
	n.StartedAt, n.FinishedAt = meta.NewTime(time.Unix(3, 0)), meta.NewTime(time.Unix(4, 0))
	w.Status.Nodes = wf.Nodes{n.ID: n}
	retry := project(t, in)
	if strings.Contains(retry.Steps[0].Diagnostic.Evidence, "initial policy rejection") || !strings.Contains(retry.Steps[0].Diagnostic.Evidence, "changed native text") {
		t.Fatal("new attempt inherited another attempt's cause", retry.Steps[0].Diagnostic)
	}
}

func TestFailureEvidenceCapturesLateOOMAfterFailedNode(t *testing.T) {
	w := nativeWorkflow()
	n := nativeNode("one", ".build", wf.NodeFailed, 1)
	w.Status.Phase, w.Status.Nodes = wf.WorkflowFailed, wf.Nodes{n.ID: n}
	p := nativePod(w, n, 137)
	p.Status.ContainerStatuses[0].State = core.ContainerState{Waiting: &core.ContainerStateWaiting{Reason: "PodInitializing"}}
	in := argojob.Projection{Workflow: w, Pods: []*core.Pod{p}, Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build"}}}}
	first := project(t, in)
	in.Previous, in.PreviousNodes = first.Steps, first.Nodes
	p.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 137, Reason: "OOMKilled", Message: "memory cgroup exceeded"}}
	second := project(t, in)
	if !strings.Contains(second.Steps[0].Diagnostic.Evidence, "OOMKilled") {
		t.Fatal("startup snapshot suppressed the late failure cause", second.Steps[0].Diagnostic.Evidence)
	}
	in.Pods, in.Previous, in.PreviousNodes = nil, second.Steps, second.Nodes
	last := project(t, in)
	if !strings.Contains(last.Steps[0].Diagnostic.Evidence, "OOMKilled") {
		t.Fatal("late OOM cause lost after Pod/event expiry")
	}
}
