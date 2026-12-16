//go:build observe_cost

package argojob_test

import (
	"context"
	"fmt"
	"github.com/oberthci/oberth/internal/testwait"
	"log/slog"
	"reflect"
	"sync"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	argofake "github.com/argoproj/argo-workflows/v4/pkg/client/clientset/versioned/fake"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	kubefake "k8s.io/client-go/kubernetes/fake"
	ktest "k8s.io/client-go/testing"
)

// This common harness also compiles at S0. Reflection selects only fields that
// exist at that slice; it never replaces the production observer or SQL path.
func costField(config any, name string, value any) {
	field := reflect.ValueOf(config).Elem().FieldByName(name)
	if field.IsValid() {
		field.Set(reflect.ValueOf(value))
	}
}

func costNow() time.Time {
	return time.Now() //nolint:forbidigo // Qualification measures elapsed wall time on the gated host.
}

type costNativeCache struct {
	*argowatch.Hub
	mu    sync.Mutex
	reads map[string]int
}

func (c *costNativeCache) Workflow(name string) (*wf.Workflow, bool) {
	c.mu.Lock()
	c.reads[name]++
	c.mu.Unlock()
	return c.Hub.Workflow(name)
}
func (c *costNativeCache) reset() { c.mu.Lock(); clear(c.reads); c.mu.Unlock() }
func (c *costNativeCache) readCounts() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]int{}
	for name, count := range c.reads {
		out[name] = count
	}
	return out
}
func (c *costNativeCache) observedTwice(names []string, before map[string]int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, name := range names {
		if c.reads[name] < before[name]+2 {
			return false
		}
	}
	return true
}
func (c *costNativeCache) unrelated(names map[string]bool) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	count := 0
	for name, n := range c.reads {
		if !names[name] {
			count += n
		}
	}
	return count
}

type costNativeProgress struct {
	*store.Store
	mu       sync.Mutex
	writes   []time.Duration
	evidence int
}

func (p *costNativeProgress) SaveProgress(ctx context.Context, id string, value stateport.Progress) error {
	start := costNow()
	err := p.Store.SaveProgress(ctx, id, value)
	p.mu.Lock()
	p.writes = append(p.writes, costNow().Sub(start))
	p.mu.Unlock()
	return err
}
func (p *costNativeProgress) CompleteEvidence(ctx context.Context, a stateport.Action, value stateport.EvidenceCompletion) error {
	err := p.Store.CompleteEvidence(ctx, a, value)
	p.mu.Lock()
	p.evidence++
	p.mu.Unlock()
	return err
}
func (p *costNativeProgress) counts() (int, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.writes), p.evidence
}
func (p *costNativeProgress) latencies() []time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]time.Duration{}, p.writes...)
}

type nativeCostFixture struct {
	store            *store.Store
	path             string
	argo             *argofake.Clientset
	kube             *kubefake.Clientset
	hub              *costNativeCache
	progress         *costNativeProgress
	executor         *argojob.Executor
	names, ids, pods []string
	matching         int
}

func costNoWatchList(action ktest.Action) (bool, watch.Interface, error) {
	if action.(interface{ GetListOptions() meta.ListOptions }).GetListOptions().SendInitialEvents != nil {
		return true, nil, apierrors.NewBadRequest("qualification uses list then watch")
	}
	return false, nil, nil
}

func newNativeCostFixture(t *testing.T, total, matching int) *nativeCostFixture {
	t.Helper()
	s, path := compositionStorePath(t)
	f := &nativeCostFixture{store: s, path: path, argo: argofake.NewSimpleClientset(), kube: kubefake.NewClientset(), matching: matching}
	registerCompositionRepository(t, s, "origin/team/repo")
	f.argo.PrependWatchReactor("workflows", costNoWatchList)
	f.kube.PrependWatchReactor("pods", costNoWatchList)
	f.kube.PrependWatchReactor("nodes", costNoWatchList)
	f.argo.PrependReactor("create", "workflows", func(action ktest.Action) (bool, runtime.Object, error) {
		w := action.(ktest.CreateAction).GetObject().(*wf.Workflow).DeepCopy()
		w.UID = types.UID("uid-" + w.Name)
		err := f.argo.Tracker().Create(wf.SchemeGroupVersion.WithResource("workflows"), w, "ci")
		return true, w, err
	})
	hubConfig := argowatch.Config{Namespace: "ci", Workflows: f.argo.ArgoprojV1alpha1().Workflows("ci"), Pods: f.kube.CoreV1().Pods("ci")}
	costField(&hubConfig, "Nodes", f.kube.CoreV1().Nodes())
	costField(&hubConfig, "Now", costNow)
	hub, err := argowatch.New(hubConfig)
	compositionOK(t, err)
	f.hub = &costNativeCache{Hub: hub, reads: map[string]int{}}
	f.progress = &costNativeProgress{Store: s}
	reporter := &reportSpy{FinishedFunc: func(_ context.Context, id string, observation argojob.Observation) error {
		t.Errorf("active replay published a terminal fact: id=%s reason=%s", id, observation.Reason)
		return nil
	}}
	config := argojob.Config{Runs: s, Progress: f.progress, Cache: f.hub, Workflows: argojob.WorkflowClient{NativeWorkflows: f.argo.ArgoprojV1alpha1().Workflows("ci")}, Now: costNow, Reporter: reporter, Logger: slog.Default()}
	costField(&config, "Timing", s)
	f.executor = newTestExecutor(t, config)
	_, err = f.kube.CoreV1().Nodes().Create(t.Context(), &core.Node{ObjectMeta: meta.ObjectMeta{Name: "assigned", UID: "node"}, Status: core.NodeStatus{Conditions: []core.NodeCondition{{Type: core.NodeMemoryPressure, Status: core.ConditionFalse, LastTransitionTime: meta.NewTime(compositionClock().Add(time.Second))}}}}, meta.CreateOptions{})
	compositionOK(t, err)
	for i := range 1024 {
		_, err := f.kube.CoreV1().Nodes().Create(t.Context(), &core.Node{ObjectMeta: meta.ObjectMeta{Name: fmt.Sprintf("unrelated-%04d", i), UID: types.UID(fmt.Sprintf("unrelated-%04d", i))}, Status: core.NodeStatus{Conditions: []core.NodeCondition{{Type: core.NodeReady, Status: core.ConditionTrue}}}}, meta.CreateOptions{})
		compositionOK(t, err)
	}
	for i := range total {
		f.seed(t, i)
	}
	t.Cleanup(func() {
		if t.Failed() {
			writes, evidence := f.progress.counts()
			t.Logf("unfinished replay progress=%d evidence=%d", writes, evidence)
		}
	})
	return f
}

func (f *nativeCostFixture) seed(t *testing.T, index int) {
	t.Helper()
	id := fmt.Sprintf("cost-%03d", index)
	request := requestForProgress()
	request.Repo = "origin/team/repo"
	request.ReceiveID = "receive-" + id
	prepared := compositionAdmission(t, id, request)
	_, err := f.store.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: prepared}}})
	compositionOK(t, err)
	b, err := f.executor.Create(t.Context(), prepared)
	compositionOK(t, err)
	w, err := f.argo.ArgoprojV1alpha1().Workflows("ci").Get(t.Context(), b.Workflow.Name, meta.GetOptions{})
	compositionOK(t, err)
	n := nativeNode("one-"+id, ".build", wf.NodeFailed, 1)
	n.Name = w.Name + ".build"
	n.StartedAt = meta.NewTime(compositionClock())
	n.FinishedAt = meta.NewTime(compositionClock().Add(2 * time.Second))
	w.Status.Phase, w.Status.Nodes = wf.WorkflowRunning, wf.Nodes{n.ID: n}
	_, err = f.argo.ArgoprojV1alpha1().Workflows("ci").Update(t.Context(), w, meta.UpdateOptions{})
	compositionOK(t, err)
	_, err = f.executor.Adopt(t.Context(), b)
	compositionOK(t, err)
	pod := nativePod(w, n, 137)
	pod.Status.Phase, pod.Status.Reason, pod.Status.Message = core.PodFailed, "Evicted", "memory pressure raw-0"
	pod.CreationTimestamp = meta.NewTime(compositionClock())
	pod.Status.ContainerStatuses[0].State.Terminated.StartedAt = n.StartedAt
	pod.Status.ContainerStatuses[0].State.Terminated.FinishedAt = n.FinishedAt
	pod.Spec.NodeName = "elsewhere"
	if index < f.matching {
		pod.Spec.NodeName = "assigned"
	}
	projection, err := argojob.Project(t.Context(), argojob.Projection{Plan: prepared.View().Plan, Workflow: w, Pods: []*core.Pod{pod}})
	compositionOK(t, err)
	if len(projection.Nodes) != 1 {
		t.Fatalf("native replay lacks admitted node facts: nodes=%d plan=%v", len(projection.Nodes), prepared.View().Plan.Entries)
	}
	_, err = f.kube.CoreV1().Pods("ci").Create(t.Context(), pod, meta.CreateOptions{})
	compositionOK(t, err)
	f.names = append(f.names, w.Name)
	f.ids = append(f.ids, id)
	f.pods = append(f.pods, pod.Name)
}

func costUntil(t *testing.T, ready func() bool) {
	t.Helper()
	ctx, cancel := testwait.Context(t)
	defer cancel()
	started := costNow()
	for !ready() {
		select {
		case <-ctx.Done():
			t.Fatalf("native cost replay did not settle after %s: %v", costNow().Sub(started), ctx.Err())
		case <-time.After(time.Millisecond):
		}
	}
}
