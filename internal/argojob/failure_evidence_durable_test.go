package argojob_test

import (
	"context"
	"errors"
	"github.com/oberthci/oberth/internal/stepmodel"
	"slices"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

type failureEventReader struct {
	items     []core.Event
	selectors []string
	err       error
}

func (r *failureEventReader) List(_ context.Context, opts meta.ListOptions) (*core.EventList, error) {
	if opts.Limit != 64 || !strings.HasPrefix(opts.FieldSelector, "involvedObject.uid=") {
		return nil, errors.New("unscoped event read")
	}
	r.selectors = append(r.selectors, opts.FieldSelector)
	return &core.EventList{Items: r.items}, r.err
}
func failureEvent(kind string, owner meta.Object, reason, message string) core.Event {
	namespace, uid := owner.GetNamespace(), owner.GetUID()
	return core.Event{ObjectMeta: meta.ObjectMeta{Namespace: namespace, UID: types.UID(reason)}, InvolvedObject: core.ObjectReference{Kind: kind, Namespace: namespace, UID: uid}, Reason: reason, Message: message}
}

func TestFailureEvidenceSurvivesEventExpiryAndStoreReopen(t *testing.T) {
	for _, oom := range []bool{false, true} {
		t.Run(map[bool]string{false: "refused", true: "oom"}[oom], func(t *testing.T) {
			failureEvidenceDurable(t, oom)
		})
	}
}

func failureEvidenceDurable(t *testing.T, oom bool) {
	t.Helper()
	p, _, native := fixture(t)
	s, path := compositionStorePath(t)
	registerCompositionRepository(t, s, "forge/org/repo")
	request := requestForProgress()
	_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: p}}})
	compositionOK(t, err)
	config := argojob.Config{Workflows: native, Runs: s, Progress: s, Now: compositionClock}
	_, err = newTestExecutor(t, config).Create(t.Context(), p)
	compositionOK(t, err)
	w := native.Object
	n := nativeNode("failed", "", wf.NodeError, 1)
	n.Name = w.Name
	n.Message = `admission rejected: limits required; token=private-value`
	w.Status.Phase, w.Status.Nodes = wf.WorkflowFailed, wf.Nodes{n.ID: n}
	cache := &fake.Cache{WorkflowObject: w}
	reader := &failureEventReader{items: []core.Event{
		failureEvent("Workflow", w, "FailedCreate", "admission denied by limits-policy; secret=private-value"),
		failureEvent("Workflow", w, "FailedAdmission", `admission webhook "other-tenant-policy-SENTINEL" rejected secret "other-tenant-secret-SENTINEL"`),
		failureEvent("Workflow", w, "FailedSecret", "password: |\n  SECRET_SENTINEL"),
		failureEvent("Workflow", &meta.ObjectMeta{Namespace: w.Namespace, UID: "foreign-workflow"}, "ForeignEvent", "FOREIGN-EVIDENCE"),
	}}
	want := "admission rejected: limits required"
	if oom {
		n.Phase, n.Message = wf.NodeFailed, "main failed"
		w.Status.Nodes[n.ID] = n
		pod := nativePod(w, n, 137)
		pod.Namespace = w.Namespace
		pod.Status.ContainerStatuses[0].State.Terminated.Reason = "OOMKilled"
		pod.Status.ContainerStatuses[0].State.Terminated.Message = "memory cgroup exceeded; password=private-value"
		cache.PodObjects = []*core.Pod{pod}
		reader.items = append(reader.items, failureEvent("Pod", pod, "OOMKilling", "memory limit reached; api_key=private-value"))
		want = "OOMKilled"
	}
	config.Events, config.Cache = reader, cache
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	config.Reporter = &reportSpy{FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
		r, err := s.Run(ctx, id)
		if err != nil {
			return err
		}
		err = s.Finish(ctx, stateport.Action{}, stateport.RunUpdate{ID: id, Revision: r.Revision, Status: o.Status, Reason: o.Reason, Detail: o.Detail, NativePhase: &o.Phase, Failure: o.Failure, Diagnostic: o.Diagnostic})
		if err == nil {
			cancel()
		}
		return err
	}}
	err = newTestExecutor(t, config).Run(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if len(reader.selectors) != 1 && !oom || oom && len(reader.selectors) != 2 {
		t.Fatalf("failure events not read by UID: %v", reader.selectors)
	}
	// Both the native events and the application's event history are now absent.
	reader.items, cache.PodObjects = nil, nil
	cutoff := compositionClock().Add(2 * time.Hour)
	compositionOK(t, s.RetainEvents(t.Context(), cutoff, cutoff))
	compositionOK(t, s.Close())
	reopened, err := store.Open(t.Context(), path, store.DefaultOptions(compositionClock))
	compositionOK(t, err)
	defer func() { compositionOK(t, reopened.Close()) }()
	steps, err := reopened.Steps(t.Context(), p.View().RunID)
	compositionOK(t, err)
	run, err := reopened.Run(t.Context(), p.View().RunID)
	compositionOK(t, err)
	requireSavedFailureEvidence(t, steps[0].Diagnostic.Evidence, want, oom)
	requireSavedFailureEvidence(t, run.Diagnostic.Evidence, want, oom)
	requireSavedFailureFacts(t, steps[0].Diagnostic, string(w.UID), oom)
	requireSavedFailureFacts(t, run.Diagnostic, string(w.UID), oom)

	n.Message = ""
	w.Status.Nodes[n.ID] = n
	restored := project(t, argojob.Projection{Workflow: w, Previous: steps, Plan: p.View().Plan})
	if !strings.Contains(restored.Steps[0].Diagnostic.Evidence, want) {
		t.Fatal("rehydration erased saved cause")
	}
}

func requireSavedFailureEvidence(t *testing.T, evidence, want string, oom bool) {
	t.Helper()
	if !strings.Contains(evidence, want) || !strings.Contains(evidence, "Workflow event FailedCreate:") || oom && !strings.Contains(evidence, "Pod event OOMKilling:") || !strings.Contains(evidence, "private-value") || strings.Contains(evidence, "FOREIGN-EVIDENCE") || !strings.Contains(evidence, "other-tenant-") || !strings.Contains(evidence, "SECRET_SENTINEL") || len(evidence) > 8192 {
		t.Fatalf("durable cause missing/unsafe: %q", evidence)
	}
}

func requireSavedFailureFacts(t *testing.T, d *stepmodel.NativeDiagnostic, uid string, oom bool) {
	t.Helper()
	if !slices.ContainsFunc(d.FailureFacts, func(f stepmodel.FailureFact) bool {
		return f.Kind == "Workflow" && f.UID == uid && f.Reason == "FailedCreate"
	}) {
		t.Fatal("reopen lost structured refusal facts", d)
	}
	if oom && !slices.ContainsFunc(d.FailureFacts, func(f stepmodel.FailureFact) bool {
		return f.Kind == "Pod" && f.Reason == "OOMKilled" && f.ExitCode != nil && *f.ExitCode == 137
	}) {
		t.Fatal("reopen lost structured OOM facts", d)
	}
}
