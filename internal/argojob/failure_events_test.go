package argojob

import (
	"context"
	"errors"
	"github.com/oberthci/oberth/internal/stepmodel"
	"io"
	"log/slog"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type failedEventRead struct{ calls int }

func (r *failedEventRead) List(context.Context, meta.ListOptions) (*core.EventList, error) {
	r.calls++
	return nil, errors.New("private event-read failure")
}

func TestFailureEvidenceReadsDoNotAffectHealthyRunsOrVerdicts(t *testing.T) {
	for _, phase := range []wf.WorkflowPhase{wf.WorkflowPending, wf.WorkflowRunning, wf.WorkflowSucceeded, wf.WorkflowFailed} {
		reader := &failedEventRead{}
		e := New(Config{Events: reader, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
		t.Cleanup(e.queue.ShutDown)
		t.Cleanup(e.collector.queue.ShutDown)
		in := Projection{Workflow: &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "run", Namespace: "ci", UID: "own-workflow"}, Status: wf.WorkflowStatus{Phase: phase, Message: "native explanation"}}}
		out, err := Project(t.Context(), in)
		if err != nil {
			t.Fatal(err)
		}
		status, reason := out.Status, out.Reason
		e.failureEvents(t.Context(), in, &out)
		if out.Status != status || out.Reason != reason {
			t.Fatal("event outage changed verdict", out)
		}
		if (reader.calls > 0) != (phase == wf.WorkflowFailed) {
			t.Fatalf("phase=%s calls=%d", phase, reader.calls)
		}
		if phase == wf.WorkflowFailed && !strings.Contains(out.Diagnostic.Evidence, "native explanation") {
			t.Fatal("event outage erased native cause")
		}
	}
}

type failureNodeReader struct{ names []string }

func (r *failureNodeReader) Get(_ context.Context, name string, _ meta.GetOptions) (*core.Node, error) {
	r.names = append(r.names, name)
	return &core.Node{ObjectMeta: meta.ObjectMeta{Name: name, UID: "node-uid"}, Status: core.NodeStatus{Conditions: []core.NodeCondition{{Type: core.NodeMemoryPressure, Status: core.ConditionTrue, Reason: "KubeletHasInsufficientMemory", Message: "available memory below threshold"}}}}, nil
}

func TestFailureEvidenceReadsAssignedNodeOnlyForEviction(t *testing.T) {
	reader := &failureNodeReader{}
	capture := failureEventCapture{executor: &Executor{config: Config{NodeConditions: reader}}, nodes: map[string]bool{}}
	healthy := &core.Pod{Spec: core.PodSpec{NodeName: "healthy-node"}}
	affected := &core.Pod{Spec: core.PodSpec{NodeName: "affected-node"}, Status: core.PodStatus{Reason: "Evicted"}}
	capture.node(t.Context(), healthy)
	capture.node(t.Context(), affected)
	capture.node(t.Context(), affected)
	if len(reader.names) != 1 || reader.names[0] != "affected-node" || len(capture.projection.Nodes) != 1 {
		t.Fatal("node read escaped failed Pod or was repeated", reader.names)
	}
	condition := capture.projection.Nodes[0].Status.Conditions[0]
	if condition.Reason != "KubeletHasInsufficientMemory" || condition.Message != "available memory below threshold" {
		t.Fatal("raw node condition lost", condition)
	}
}

func TestFailureEvidenceReadsWorkflowEventsForQuotaRefusalWithoutNodes(t *testing.T) {
	reader := &failedEventRead{}
	e := New(Config{Events: reader, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	t.Cleanup(e.queue.ShutDown)
	t.Cleanup(e.collector.queue.ShutDown)
	in := Projection{Workflow: &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "run", Namespace: "ci", UID: "own-workflow"}, Status: wf.WorkflowStatus{Phase: wf.WorkflowPending, Message: "pods is forbidden: exceeded quota: build-pods"}}}
	out, err := Project(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	e.failureEvents(t.Context(), in, &out)
	if reader.calls != 1 || out.Status != stepmodel.RunQueued || !strings.Contains(out.Diagnostic.Evidence, "exceeded quota: build-pods") {
		t.Fatal("quota refusal skipped failure-time event capture", reader.calls, out)
	}
}
