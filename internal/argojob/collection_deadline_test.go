package argojob

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	argofake "github.com/argoproj/argo-workflows/v4/pkg/client/clientset/versioned/fake"
	argotyped "github.com/argoproj/argo-workflows/v4/pkg/client/clientset/versioned/typed/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"golang.org/x/time/rate"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	kubefake "k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
	clockfake "k8s.io/utils/clock/testing"
)

type deadlineRecords struct {
	ttlEvidence
	row                 stateport.Run
	failure             string
	begins, puts, marks int
}

func (s *deadlineRecords) Run(context.Context, string) (stateport.Run, error) {
	if s.failure == "missing-run-record" {
		return stateport.Run{}, publicerr.New(publicerr.NotFound, "Run is absent", "Inspect the Workflow.", nil)
	}
	r := s.row.Clone()
	r.EvidenceComplete = s.complete[r.ID]
	return r, nil
}
func (s *deadlineRecords) BeginEvidence(context.Context, stateport.Action, stateport.EvidenceStart) (int64, error) {
	s.begins++
	if s.failure == "store-begin-refusal" {
		return 0, publicerr.New(publicerr.InvalidInput, "Evidence was refused", "Inspect the recorded nodes.", nil)
	}
	return 1, nil
}
func (s *deadlineRecords) PutNodes(ctx context.Context, a stateport.Action, b stateport.NodeBatch) error {
	s.puts++
	if s.failure == "store-put-refusal" {
		return publicerr.New(publicerr.InvalidInput, "Evidence was refused", "Inspect the recorded nodes.", nil)
	}
	return s.ttlEvidence.PutNodes(ctx, a, b)
}
func (s *deadlineRecords) AdvanceNative(ctx context.Context, id string) error {
	s.marks++
	if s.failure == "missing-run-record" {
		return publicerr.New(publicerr.NotFound, "Run is absent", "Inspect the Workflow.", nil)
	}
	return s.ttlEvidence.AdvanceNative(ctx, id)
}

type deadlineLogs struct {
	ttlLogs
	terminating bool
}

func (l *deadlineLogs) Archived(ctx context.Context, id string, entries []runlog.ContainerLog) (bool, error) {
	if l.terminating {
		return false, apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "archive", errorsNamespaceTerminating())
	}
	return l.ttlLogs.Archived(ctx, id, entries)
}

func errorsNamespaceTerminating() error {
	return &apierrors.StatusError{ErrStatus: meta.Status{Reason: meta.StatusReasonForbidden, Message: "namespace is terminating", Details: &meta.StatusDetails{Causes: []meta.StatusCause{{Type: core.NamespaceTerminatingCause}}}}}
}

type deadlineTrial struct {
	executor *Executor
	client   argotyped.WorkflowInterface
	clock    *clockfake.FakeClock
	records  *deadlineRecords
	output   *bytes.Buffer
	name     string
}

func newDeadlineTrial(t *testing.T, failure string) deadlineTrial {
	t.Helper()
	e, seed, native, now := reviewR2Executor(t, &reviewR2Reporter{})
	t.Cleanup(e.collector.queue.ShutDown)
	e.Untrack(seed.binding.Workflow.Name)
	clock := clockfake.NewFakeClock(*now)
	w := native.w.DeepCopy()
	w.ResourceVersion = "1"
	w.Finalizers = []string{nativebinding.RecordFinalizer, "another.ci/owner"}
	w.Status.FinishedAt = meta.NewTime(clock.Now())
	n := w.Status.Nodes["n"]
	n.Outputs = &wf.Outputs{ExitCode: new("0")}
	w.Status.Nodes[n.ID] = n
	client := argofake.NewSimpleClientset(w)
	kube := kubefake.NewClientset()
	logs := &deadlineLogs{terminating: failure == "terminating-namespace"}
	if logs.terminating {
		requireDeadlineNamespace(t, kube, client, w.Namespace)
	}
	b := seed.binding
	row := stateport.Run{RunSummary: stepmodel.RunSummary{ID: b.RunID, Status: stepmodel.RunPassed}, RepositoryID: b.RepositoryID,
		Origin:    model.RunOrigin{WorkflowName: b.Workflow.Name, WorkflowUID: b.Workflow.UID},
		Admission: admissioncontract.PreparedView{RunID: b.RunID, Digest: b.Identity, SpecDigest: b.SpecSHA256, Repository: b.Revision.Repository, CommitSHA: b.Revision.Commit, Ref: b.Ref, Trigger: model.TriggerBranch, Plan: seed.plan, Identity: admissioncontract.IdentityEvidence{Namespace: b.Workflow.Namespace}}}
	records := &deadlineRecords{ttlEvidence: ttlEvidence{nodes: map[string][]stateport.Node{}, complete: map[string]bool{}, archives: map[string]bool{}}, row: row, failure: failure}
	var output bytes.Buffer
	collector := e.collector
	collector.config.Now = clock.Now
	collector.config.Workflows = WorkflowClient{NativeWorkflows: client.ArgoprojV1alpha1().Workflows(w.Namespace)}
	collector.config.Cache = ttlCache{client.ArgoprojV1alpha1().Workflows(w.Namespace), kube}
	collector.config.Pods = ttlPods{kube: kube}
	collector.config.Runs, collector.config.Progress, collector.config.Archives, collector.config.Logs = records, records, records, logs
	collector.config.Logger = slog.New(slog.NewJSONHandler(&output, nil))
	collector.collectionReads = rate.NewLimiter(rate.Inf, 1)
	if failure == "missing-store-config" {
		collector.config.Runs, collector.config.Progress = nil, nil
	}
	return deadlineTrial{collector, client.ArgoprojV1alpha1().Workflows(w.Namespace), clock, records, &output, w.Name}
}

func requireDeadlineNamespace(t *testing.T, kube *kubefake.Clientset, client *argofake.Clientset, namespace string) {
	t.Helper()
	_, err := kube.CoreV1().Namespaces().Create(t.Context(), &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: namespace}, Status: core.NamespaceStatus{Phase: core.NamespaceTerminating}}, meta.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// Draining collection must not depend on changing Workflow retention or
	// creating any replacement resource in the terminating namespace.
	client.PrependReactor("patch", "workflows", func(action ktesting.Action) (bool, runtime.Object, error) {
		var patch []struct{ Path string }
		if err := json.Unmarshal(action.(ktesting.PatchAction).GetPatch(), &patch); err != nil {
			return true, nil, err
		}
		for _, op := range patch {
			if !strings.HasPrefix(op.Path, "/metadata/") {
				return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "workflows"}, action.(ktesting.PatchAction).GetName(), errorsNamespaceTerminating())
			}
		}
		return false, nil, nil
	})
}

func TestCollectionDeadline(t *testing.T) {
	for _, failure := range []string{"store-begin-refusal", "store-put-refusal", "missing-run-record", "missing-store-config", "terminating-namespace", "absent-workflow"} {
		t.Run(failure, func(t *testing.T) { collectionDeadlineCase(t, failure) })
	}
}

func collectionDeadlineCase(t *testing.T, failure string) {
	t.Helper()
	f := newDeadlineTrial(t, failure)
	tr := primeCollectionDeadline(t, f, failure)
	f.clock.SetTime(tr.collectionUntil.Add(-time.Nanosecond))
	f.executor.process(t.Context(), f.name)
	if f.executor.tracked[f.name] == nil || f.records.marks != 0 {
		t.Fatal("collection invalidated evidence before the deadline")
	}
	if !tr.archiveRetryAt.Equal(tr.collectionUntil) {
		t.Fatal("retry was not capped at the deadline")
	}
	f.clock.Step(time.Nanosecond)
	f.executor.process(t.Context(), f.name)
	assertCollectionGivenUp(t, f, failure)
	assertCollectionStaysSettled(t, f)
}

func primeCollectionDeadline(t *testing.T, f deadlineTrial, failure string) *tracking {
	t.Helper()
	e := f.executor
	if !e.resumeCollection(t.Context(), f.name) || e.tracked[f.name] == nil {
		t.Fatal("failed run record was dropped before its collection deadline")
	}
	if failure == "absent-workflow" {
		if err := f.client.Delete(t.Context(), f.name, meta.DeleteOptions{}); err != nil {
			t.Fatal(err)
		}
		f.records.complete[f.records.row.ID] = true
	}
	for range observationAttempts + 1 {
		e.process(t.Context(), f.name)
	}
	tr := e.tracked[f.name]
	if tr == nil || f.records.marks != 0 || e.config.Metrics.IncompleteEvidence.Load() != 0 {
		t.Fatal("collection gave up before its one deadline")
	}
	if !strings.Contains(f.output.String(), reasonCollectionDeferred) || strings.Contains(f.output.String(), "run log archive deferred") {
		t.Fatal("deferred evidence is labelled as log-only work", f.output.String())
	}
	return tr
}

func assertCollectionStaysSettled(t *testing.T, f deadlineTrial) {
	t.Helper()
	e := f.executor
	for range 3 {
		f.clock.Step(collectionTimeout)
		e.process(t.Context(), f.name)
		if e.resumeCollection(t.Context(), f.name) {
			t.Fatal("give-up resumed collection after finalizer release")
		}
	}
	if strings.Count(f.output.String(), `"level":"ERROR"`) != 1 || e.config.Metrics.IncompleteEvidence.Load() != 1 {
		t.Fatal("give-up must emit one incomplete outcome", f.output.String())
	}
}

func assertCollectionGivenUp(t *testing.T, f deadlineTrial, failure string) {
	t.Helper()
	assertCollectionReleased(t, f, failure)
	assertCollectionVisibility(t, f)
	wantMarks := 1
	if failure == "missing-store-config" {
		wantMarks = 0
	}
	if f.records.marks != wantMarks {
		t.Fatal("give-up did not invalidate existing evidence once", f.records.marks)
	}
	if failure != "missing-run-record" && f.records.complete[f.records.row.ID] {
		t.Fatal("give-up left native evidence eligible")
	}
	assertCollectionWriteRefusal(t, f, failure)
}

func assertCollectionReleased(t *testing.T, f deadlineTrial, failure string) {
	t.Helper()
	w, err := f.client.Get(t.Context(), f.name, meta.GetOptions{})
	if failure == "absent-workflow" {
		if !apierrors.IsNotFound(err) {
			t.Fatal("absent Workflow was recreated", err)
		}
	} else if err != nil || slices.Contains(w.Finalizers, nativebinding.RecordFinalizer) || !slices.Contains(w.Finalizers, "another.ci/owner") || w.Annotations[collectionIncompleteAnnotation] != reasonCollectionIncomplete {
		t.Fatal("deadline leaked a finalizer or lost the incomplete reason", w, err)
	}
}

func assertCollectionVisibility(t *testing.T, f deadlineTrial) {
	t.Helper()
	if f.executor.tracked[f.name] != nil || f.executor.config.Metrics.IncompleteEvidence.Load() != 1 || strings.Count(f.output.String(), `"level":"ERROR"`) != 1 {
		t.Fatal("deadline did not settle visibly", f.output.String())
	}
	if !strings.Contains(f.output.String(), `"msg":"`+reasonCollectionIncomplete+`"`) || len(reasonCollectionIncomplete) > 40 {
		t.Fatal("incomplete evidence has no bounded reason", f.output.String())
	}
}

func assertCollectionWriteRefusal(t *testing.T, f deadlineTrial, failure string) {
	t.Helper()
	if failure == "store-begin-refusal" && f.records.begins == 0 || failure == "store-put-refusal" && f.records.puts == 0 {
		t.Fatal("test did not reach its permanent store refusal")
	}
}

func TestCollectionDeadlineSurvivesRestart(t *testing.T) {
	f := newDeadlineTrial(t, "store-begin-refusal")
	if !f.executor.resumeCollection(t.Context(), f.name) {
		t.Fatal("collection was not restored")
	}
	first := f.executor.tracked[f.name]
	if err := f.executor.startCollection(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	f.clock.Step(collectionTimeout / 2)
	restarted := newTestExecutor(t, f.executor.config)
	t.Cleanup(restarted.queue.ShutDown)
	t.Cleanup(restarted.collector.queue.ShutDown)
	if !restarted.collector.resumeCollection(t.Context(), f.name) {
		t.Fatal("restart did not restore collection")
	}
	second := restarted.collector.tracked[f.name]
	if err := restarted.collector.startCollection(t.Context(), second); err != nil {
		t.Fatal(err)
	}
	if !second.collectionUntil.Equal(first.collectionUntil) {
		t.Fatal("restart extended the one native-Finish collection deadline", first.collectionUntil, second.collectionUntil)
	}
}

func TestCollectionDeadlinePreservesReboundWorkflow(t *testing.T) {
	f := newDeadlineTrial(t, "store-begin-refusal")
	if !f.executor.resumeCollection(t.Context(), f.name) {
		t.Fatal("collection was not restored")
	}
	tr := f.executor.tracked[f.name]
	if err := f.executor.startCollection(t.Context(), tr); err != nil {
		t.Fatal(err)
	}
	w, err := f.client.Get(t.Context(), f.name, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	w.Labels[nativebinding.RunLabel] = "new-run"
	_, err = f.client.Update(t.Context(), w, meta.UpdateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	f.clock.SetTime(tr.collectionUntil)
	f.executor.process(t.Context(), f.name)
	w, err = f.client.Get(t.Context(), f.name, meta.GetOptions{})
	if err != nil || !slices.Contains(w.Finalizers, nativebinding.RecordFinalizer) || w.Annotations[collectionIncompleteAnnotation] != "" {
		t.Fatal("old collection released the rebound run's finalizer", w, err)
	}
}

func TestCollectionDeadlinePreservesUnheldHistory(t *testing.T) {
	for _, failure := range []string{"store-begin-refusal", "missing-run-record", "missing-store-config"} {
		t.Run(failure, func(t *testing.T) {
			f := newDeadlineTrial(t, failure)
			w, err := f.client.Get(t.Context(), f.name, meta.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			w.Finalizers = []string{"another.ci/owner"}
			w.Status.FinishedAt = meta.NewTime(f.clock.Now().Add(-2 * collectionTimeout))
			w, err = f.client.Update(t.Context(), w, meta.UpdateOptions{})
			if err != nil {
				t.Fatal(err)
			}
			before, _ := json.Marshal(w)
			f.records.complete[f.records.row.ID] = true
			if !f.executor.resumeCollection(t.Context(), f.name) {
				t.Fatal("unheld history was not restored")
			}
			tr := f.executor.tracked[f.name]
			if err := f.executor.startCollection(t.Context(), tr); err != nil {
				t.Fatal(err)
			}
			if !tr.collectionUntil.Equal(f.clock.Now().Add(collectionTimeout)) {
				t.Fatal("old unheld history skipped collection before its first attempt")
			}
			f.clock.SetTime(tr.collectionUntil)
			f.executor.process(t.Context(), f.name)
			assertCollectionHistoryUnchanged(t, f, tr, before)
		})
	}
}

func assertCollectionHistoryUnchanged(t *testing.T, f deadlineTrial, tr *tracking, before []byte) {
	t.Helper()
	w, err := f.client.Get(t.Context(), f.name, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if w.Annotations[collectionDeadlineAnnotation] != tr.collectionUntil.UTC().Format(time.RFC3339Nano) {
		t.Fatal("historical collection lost its durable deadline")
	}
	delete(w.Annotations, collectionDeadlineAnnotation)
	after, _ := json.Marshal(w)
	if !bytes.Equal(before, after) || f.records.marks != 0 || !f.records.complete[f.records.row.ID] || f.executor.config.Metrics.IncompleteEvidence.Load() != 0 {
		t.Fatal("collection deadline rewrote unheld history", w)
	}
	if f.executor.tracked[f.name] != nil {
		t.Fatal("expired historical collection is still tracked")
	}
}

func (*deadlineLogs) Assist(_ context.Context, _ string, _ runlog.ContainerLog, input runlog.AssistCapture) error {
	return input.Source.Close()
}
