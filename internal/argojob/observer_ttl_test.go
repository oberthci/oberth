package argojob

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	argofake "github.com/argoproj/argo-workflows/v4/pkg/client/clientset/versioned/fake"
	argotyped "github.com/argoproj/argo-workflows/v4/pkg/client/clientset/versioned/typed/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"golang.org/x/time/rate"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	kubefake "k8s.io/client-go/kubernetes/fake"
	clockfake "k8s.io/utils/clock/testing"
)

const ttlBurstSize = 64

type ttlRunPort interface{ Runs }

type ttlEvidence struct {
	ttlRunPort
	reviewR2Progress
	nodes    map[string][]stateport.Node
	complete map[string]bool
	archives map[string]bool
}

func (p *ttlEvidence) Run(_ context.Context, id string) (stateport.Run, error) {
	return stateport.Run{RunSummary: stepmodel.RunSummary{ID: id}, EvidenceComplete: p.complete[id]}, nil
}
func (*ttlEvidence) Steps(context.Context, string) ([]stepmodel.RunStep, error) { return nil, nil }
func (p *ttlEvidence) Nodes(_ context.Context, id string) ([]stateport.Node, error) {
	return p.nodes[id], nil
}

func (p *ttlEvidence) PutNodes(_ context.Context, _ stateport.Action, b stateport.NodeBatch) error {
	p.nodes[b.RunID] = slices.Clone(b.Nodes)
	return nil
}
func (p *ttlEvidence) CompleteEvidence(_ context.Context, _ stateport.Action, c stateport.EvidenceCompletion) error {
	p.complete[c.RunID] = true
	return nil
}
func (p *ttlEvidence) AdvanceNative(ctx context.Context, id string) error {
	delete(p.complete, id)
	return p.reviewR2Progress.AdvanceNative(ctx, id)
}
func (p *ttlEvidence) ArchiveReady(_ context.Context, id, _ string) (bool, error) {
	return p.archives[id], nil
}
func (p *ttlEvidence) CompleteArchive(_ context.Context, id, _ string, _ bool) error {
	p.archives[id] = true
	return nil
}

type ttlLogs struct{ reviewBlockedLogStore }

func (*ttlLogs) Archived(context.Context, string, []runlog.ContainerLog) (bool, error) {
	return true, nil
}

type ttlPods struct {
	Pods
	kube *kubefake.Clientset
}

func (p ttlPods) Get(ctx context.Context, name string, opts meta.GetOptions) (*core.Pod, error) {
	return p.kube.CoreV1().Pods("ci").Get(ctx, name, opts)
}

func (p ttlPods) List(ctx context.Context, opts meta.ListOptions) (*core.PodList, error) {
	return p.kube.CoreV1().Pods("ci").List(ctx, opts)
}
func (p ttlPods) Delete(ctx context.Context, name string, opts meta.DeleteOptions) error {
	return p.kube.CoreV1().Pods("ci").Delete(ctx, name, opts)
}

type ttlCache struct {
	workflows argotyped.WorkflowInterface
	pods      *kubefake.Clientset
}

func (c ttlCache) Workflow(name string) (*wf.Workflow, bool) {
	w, err := c.workflows.Get(context.Background(), name, meta.GetOptions{})
	return w, err == nil
}
func (c ttlCache) Pods(name string) []*core.Pod {
	list, err := c.pods.CoreV1().Pods("ci").List(context.Background(), meta.ListOptions{LabelSelector: "workflows.argoproj.io/workflow=" + name})
	if err != nil {
		return nil
	}
	out := make([]*core.Pod, 0, len(list.Items))
	for i := range list.Items {
		out = append(out, &list.Items[i])
	}
	return out
}
func (ttlCache) OnChange(func(string)) {}

// Model TTL DELETE and Kubernetes' finalizer gate, including the last-finalizer
// patch completing a pending delete. The generated fake does not implement GC.
func ttlGC(t *testing.T, client argotyped.WorkflowInterface, now time.Time) int {
	t.Helper()
	list, err := client.List(t.Context(), meta.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	deleted := 0
	for _, w := range list.Items {
		if now.Before(w.Status.FinishedAt.Add(time.Second)) {
			continue
		}
		if len(w.Finalizers) == 0 {
			err = client.Delete(t.Context(), w.Name, meta.DeleteOptions{})
			deleted++
		} else if w.DeletionTimestamp == nil {
			stamp := meta.NewTime(now)
			w.DeletionTimestamp = &stamp
			_, err = client.Update(t.Context(), &w, meta.UpdateOptions{})
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return deleted
}

func TestTerminalEvidenceSurvivesCancelledBurstTTL(t *testing.T) {
	t.Parallel()
	e, seed, _, now := reviewR2Executor(t, &reviewR2Reporter{})
	t.Cleanup(e.collector.queue.ShutDown)
	e.Untrack(seed.binding.Workflow.Name)
	clock := clockfake.NewFakeClock(*now)
	group := argofake.NewSimpleClientset().ArgoprojV1alpha1()
	client := group.Workflows("ci")
	cache := ttlCache{client, kubefake.NewClientset()}
	progress := &ttlEvidence{nodes: map[string][]stateport.Node{}, complete: map[string]bool{}, archives: map[string]bool{}}
	for _, owner := range []*Executor{e, e.collector} {
		owner.config.Now, owner.config.Cache = clock.Now, cache
		owner.config.Workflows = WorkflowClient{Client: group, Namespace: "ci"}
		owner.config.Pods = ttlPods{kube: cache.pods}
		owner.config.Runs, owner.config.Progress, owner.config.Archives, owner.config.Logs = progress, progress, progress, &ttlLogs{}
		owner.collectionReads = rate.NewLimiter(rate.Inf, 1)
	}
	for i := range ttlBurstSize {
		seedTTLCancellation(t, e, seed, i)
		clock.Step(2 * time.Second)
	}
	if deleted := ttlGC(t, client, clock.Now()); deleted != 0 {
		t.Fatal("TTL bypassed the record finalizer", deleted)
	}
	for i := range ttlBurstSize {
		name := fmt.Sprint("run-", i)
		e.process(t.Context(), name)
		if !progress.complete[name] || len(progress.nodes[name]) != 1 || progress.nodes[name][0].Status != stepmodel.StepFailed || *progress.nodes[name][0].Exit != 143 {
			t.Fatalf("terminal evidence lost behind TTL: %s complete=%t nodes=%+v", name, progress.complete[name], progress.nodes[name])
		}
		// Missing Pod coverage waits only for the existing evidence grace.
		clock.Step(time.Minute)
		e.process(t.Context(), name)
	}
	if progress.invalidated != 0 || len(e.tracked) != 0 {
		t.Fatal("queue delay invalidated evidence or leaked live tracking", progress.invalidated, len(e.tracked))
	}
	drainTTLBurst(t, e, seed, clock)
}

func TestExpiredObservationReadsOnceWithinBudget(t *testing.T) {
	t.Parallel()
	for _, complete := range []bool{false, true} {
		t.Run(fmt.Sprint(complete), func(t *testing.T) {
			e, tr, _, now := reviewR2Executor(t, &reviewR2Reporter{})
			t.Cleanup(e.collector.queue.ShutDown)
			e.config.ObservationTimeout = 10 * time.Millisecond
			blocked := &occupiedCollection{started: make(chan struct{})}
			e.config.Workflows = blocked
			tr.completed, tr.previousComplete = true, complete
			tr.evidenceUntil = now.Add(-time.Minute)
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			e.process(ctx, tr.binding.Workflow.Name)
			select {
			case <-blocked.started:
			default:
				t.Fatal("expiry skipped its final native read")
			}
			want := 0
			if ctx.Err() != nil || len(e.tracked) != 0 || e.config.Progress.(*reviewR2Progress).invalidated != want {
				t.Fatal("final read exceeded its budget, leaked tracking or discarded durable evidence")
			}
		})
	}
}

func TestExpiredEvidenceUsesOnlyTheCollectionGiveupMarker(t *testing.T) {
	e, tr, native, now := reviewR2Executor(t, &reviewR2Reporter{})
	t.Cleanup(e.collector.queue.ShutDown)
	native.w.Status.FinishedAt = meta.NewTime(*now)
	tr.completed = true
	tr.evidenceUntil = now.Add(-time.Minute)
	e.process(t.Context(), tr.binding.Workflow.Name)
	if e.config.Progress.(*reviewR2Progress).invalidated != 0 || e.config.Metrics.IncompleteEvidence.Load() != 0 {
		t.Fatal("live expiry invalidated evidence before collection's outcome")
	}
	archive := e.collector.tracked[tr.binding.Workflow.Name]
	if archive == nil {
		t.Fatal("expired observation lost its collection handoff")
	}
	if err := e.collector.startCollection(t.Context(), archive); err != nil {
		t.Fatal(err)
	}
	until := archive.collectionUntil
	*now = now.Add(time.Minute)
	if err := e.collector.startCollection(t.Context(), archive); err != nil {
		t.Fatal(err)
	}
	if !archive.collectionUntil.Equal(until) {
		t.Fatal("the collection deadline moved")
	}
}

func seedTTLCancellation(t *testing.T, e *Executor, seed *tracking, i int) {
	t.Helper()
	b := seed.binding
	b.RunID, b.Workflow.Name, b.Workflow.UID = fmt.Sprint("run-", i), fmt.Sprint("run-", i), fmt.Sprint("uid-", i)
	w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: b.Workflow.Name, Namespace: b.Workflow.Namespace, UID: types.UID(b.Workflow.UID)}}
	w.ResourceVersion = "1"
	w.Finalizers = []string{nativebinding.RecordFinalizer}
	w.Spec.TTLStrategy = &wf.TTLStrategy{SecondsAfterCompletion: new(int32(1))}
	w.Spec.Shutdown, w.Status.Phase = wf.ShutdownStrategyTerminate, wf.WorkflowFailed
	w.Status.FinishedAt = meta.NewTime(e.config.Now())
	w.Status.Nodes = wf.Nodes{"n": {ID: "n", Name: w.Name + ".build", Type: wf.NodeTypePod, Phase: wf.NodePending}}
	stampSubmission(w, admissioncontract.PreparedView{RunID: b.RunID, Ref: b.Ref, CommitSHA: b.Revision.Commit, SpecDigest: b.SpecSHA256, Trigger: "branch"}, b.RepositoryID)
	if _, err := e.config.Workflows.Create(t.Context(), w, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	e.track(b, seed.plan, trackingSeed{})
	e.process(t.Context(), w.Name)
	// Workflow and Pod watches are independent. The final cancelled node
	// arrives while this name waits behind the rest of the burst.
	n := w.Status.Nodes["n"]
	n.Phase, n.Outputs = wf.NodeFailed, &wf.Outputs{ExitCode: new("143")}
	w.Status.Nodes[n.ID] = n
	if _, err := e.config.Cache.(ttlCache).workflows.Update(t.Context(), w, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
}

func drainTTLBurst(t *testing.T, e *Executor, seed *tracking, clock *clockfake.FakeClock) {
	t.Helper()
	progress := e.config.Progress.(*ttlEvidence)
	client := e.config.Cache.(ttlCache).workflows
	for i := range ttlBurstSize {
		name := fmt.Sprint("run-", i)
		owner := e.collector
		if i%2 == 0 {
			progress.archives[name] = true
			owner.Untrack(name)
			w, err := client.Get(t.Context(), name, meta.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			b := seed.binding
			b.RunID, b.Workflow.Name, b.Workflow.UID = name, name, string(w.UID)
			owner.track(b, seed.plan, trackingSeed{completed: true, archiveOnly: true})
		}
		clock.Step(collectionInterval)
		owner.process(t.Context(), name)
		w, err := client.Get(t.Context(), name, meta.GetOptions{})
		if err != nil || slices.Contains(w.Finalizers, nativebinding.RecordFinalizer) || !progress.complete[name] || !progress.archives[name] {
			t.Fatal("cancel/restart leaked its finalizer or lost evidence", name, w, err)
		}
	}
	if deleted := ttlGC(t, client, clock.Now()); deleted != ttlBurstSize || len(e.collector.tracked) != 0 {
		t.Fatal("TTL did not collect all recorded cancellations", deleted, len(e.collector.tracked))
	}
}
