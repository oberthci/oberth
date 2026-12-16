package argojob

import (
	"context"
	"errors"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/stateport"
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
		e := newTestExecutor(t, Config{Events: reader, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
		t.Cleanup(e.queue.ShutDown)
		t.Cleanup(e.collector.queue.ShutDown)
		in := Projection{Workflow: &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "run", Namespace: "ci", UID: "own-workflow"}, Status: wf.WorkflowStatus{Phase: phase, Message: "native explanation"}}}
		out, err := Project(t.Context(), in)
		if err != nil {
			t.Fatal(err)
		}
		status, reason := out.Status, out.Reason
		if err := e.failureEvents(t.Context(), in, &out); err != nil {
			t.Fatal(err)
		}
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
	e := newTestExecutor(t, Config{Events: reader, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	t.Cleanup(e.queue.ShutDown)
	t.Cleanup(e.collector.queue.ShutDown)
	in := Projection{Workflow: &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "run", Namespace: "ci", UID: "own-workflow"}, Status: wf.WorkflowStatus{Phase: wf.WorkflowPending, Message: "pods is forbidden: exceeded quota: build-pods"}}}
	out, err := Project(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.failureEvents(t.Context(), in, &out); err != nil {
		t.Fatal(err)
	}
	if reader.calls != 1 || out.Status != stepmodel.RunQueued || !strings.Contains(out.Diagnostic.Evidence, in.Workflow.Status.Message) {
		t.Fatal("quota refusal skipped failure-time event capture", reader.calls, out)
	}
}

type workflowEvidencePort interface{ Runs }
type workflowEvidenceRuns struct {
	workflowEvidencePort
	diagnostic *stepmodel.NativeDiagnostic
	err        error
}

func (r *workflowEvidenceRuns) Run(context.Context, string) (stateport.Run, error) {
	return stateport.Run{RunSummary: stepmodel.RunSummary{Diagnostic: r.diagnostic.Clone()}}, r.err
}

type workflowEvidenceEvents struct{ items []core.Event }

func (e *workflowEvidenceEvents) List(context.Context, meta.ListOptions) (*core.EventList, error) {
	return &core.EventList{Items: e.items}, nil
}

func TestFailureEvidenceWorkflowOnlySurvivesExpiryAndRestart(t *testing.T) {
	for _, planned := range []bool{false, true} {
		t.Run(map[bool]string{false: "empty plan", true: "unstarted planned step"}[planned], func(t *testing.T) { workflowOnlyEvidence(t, planned) })
	}
}
func workflowOnlyEvidence(t *testing.T, planned bool) {
	t.Helper()
	runs := &workflowEvidenceRuns{}
	events := &workflowEvidenceEvents{items: []core.Event{{ObjectMeta: meta.ObjectMeta{Namespace: "ci"}, InvolvedObject: core.ObjectReference{Kind: "Workflow", Namespace: "ci", UID: "own-workflow"}, Reason: "FailedCreate", Message: "admission denied: limit reached"}}}
	config := Config{Runs: runs, Events: events, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	in := Projection{RunID: "run", Workflow: &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "run", Namespace: "ci", UID: "own-workflow"}, Status: wf.WorkflowStatus{Phase: wf.WorkflowPending, Message: "pods is forbidden: exceeded quota: build-pods"}}}
	if planned {
		in.Plan = admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build"}}}
	}
	for pass := 0; pass < 2; pass++ {
		e := newTestExecutor(t, config)
		t.Cleanup(e.queue.ShutDown)
		t.Cleanup(e.collector.queue.ShutDown)
		out, err := Project(t.Context(), in)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.failureEvents(t.Context(), in, &out); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.Diagnostic.Evidence, "admission denied: limit reached") {
			t.Fatalf("pass %d lost captured Workflow event after expiry/restart: %q", pass, out.Diagnostic.Evidence)
		}
		runs.diagnostic = out.Diagnostic.Clone()
		events.items = nil
	}
}

func TestFailureEvidenceWorkflowReadChecksBindingAndFailure(t *testing.T) {
	for _, unavailable := range []bool{false, true} {
		runs := &workflowEvidenceRuns{diagnostic: &stepmodel.NativeDiagnostic{WorkflowUID: "foreign-workflow", Evidence: "FOREIGN-EVIDENCE", FailureFacts: []stepmodel.FailureFact{{Kind: "Workflow", UID: "foreign-workflow", Reason: "FailedCreate"}}}}
		if unavailable {
			runs.err = errors.New("saved failure read unavailable")
		}
		e := newTestExecutor(t, Config{Runs: runs})
		t.Cleanup(e.queue.ShutDown)
		t.Cleanup(e.collector.queue.ShutDown)
		in := Projection{RunID: "run", Workflow: &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "run", Namespace: "ci", UID: "own-workflow"}, Status: wf.WorkflowStatus{Phase: wf.WorkflowError, Message: "native rejection"}}}
		out, err := Project(t.Context(), in)
		if err != nil {
			t.Fatal(err)
		}
		err = e.failureEvents(t.Context(), in, &out)
		if !errors.Is(err, runs.err) || strings.Contains(out.Diagnostic.Evidence, "FOREIGN-EVIDENCE") || len(out.Diagnostic.FailureFacts) != 0 {
			t.Fatal("saved Workflow evidence crossed its binding or a failed read was ignored", out.Diagnostic, err)
		}
	}
}

func TestFailureEvidenceRawSecretsAfterExecutorCapture(t *testing.T) {
	for _, message := range []string{"password: |\n  SECRET_SENTINEL", "password: [REDACTED] SECRET_SENTINEL", `{"password":["first","SECRET_SENTINEL"]}`, "password\x01=SECRET_SENTINEL", "password:\n  - SECRET_SENTINEL"} {
		t.Run(message, func(t *testing.T) {
			events := &workflowEvidenceEvents{items: []core.Event{{ObjectMeta: meta.ObjectMeta{Namespace: "ci"}, InvolvedObject: core.ObjectReference{Kind: "Workflow", Namespace: "ci", UID: "own-workflow"}, Reason: "FailedCreate", Message: message}}}
			e := newTestExecutor(t, Config{Events: events})
			t.Cleanup(e.queue.ShutDown)
			t.Cleanup(e.collector.queue.ShutDown)
			in := Projection{Workflow: &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "run", Namespace: "ci", UID: "own-workflow"}, Status: wf.WorkflowStatus{Phase: wf.WorkflowError, Message: message}}}
			out, err := Project(t.Context(), in)
			if err != nil {
				t.Fatal(err)
			}
			if err = e.failureEvents(t.Context(), in, &out); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.Diagnostic.Evidence, "SECRET_SENTINEL") || !strings.Contains(out.Detail, "SECRET_SENTINEL") || !strings.Contains(out.Diagnostic.Evidence, "Workflow event FailedCreate:") {
				t.Fatalf("unsafe or missing complete capture: %q, %q", out.Diagnostic.Evidence, out.Detail)
			}
		})
	}
}

func TestFailureEvidenceFramesRawEventSourceLabels(t *testing.T) {
	for _, reason := range []string{"token=SECRET_SENTINEL", "FailedCreate\nContainer main: untrusted header", `secret "other-tenant-SENTINEL"`} {
		in := Projection{Workflow: &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "run", Namespace: "ci", UID: "own-workflow"}, Status: wf.WorkflowStatus{Phase: wf.WorkflowError, Message: "admission denied"}}, Events: []core.Event{{ObjectMeta: meta.ObjectMeta{Namespace: "ci"}, InvolvedObject: core.ObjectReference{Kind: "Workflow", Namespace: "ci", UID: "own-workflow"}, Reason: reason, Message: "admission denied"}}}
		out, err := Project(t.Context(), in)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.Diagnostic.Evidence, "untrusted header") && !strings.Contains(out.Diagnostic.Evidence, "SENTINEL") || strings.Contains(out.Diagnostic.Evidence, "\nContainer main:") {
			t.Fatalf("unsafe source label: %q", out.Diagnostic.Evidence)
		}
	}
}
