package argojob_test

import (
	"context"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	kubefake "k8s.io/client-go/kubernetes/fake"
	coretyped "k8s.io/client-go/kubernetes/typed/core/v1"
	ktesting "k8s.io/client-go/testing"
)

type collectedPodClient struct {
	*fake.Pods
	native coretyped.PodInterface
}

func (p collectedPodClient) Get(ctx context.Context, name string, opts meta.GetOptions) (*core.Pod, error) {
	return p.native.Get(ctx, name, opts)
}
func (p collectedPodClient) List(ctx context.Context, opts meta.ListOptions) (*core.PodList, error) {
	return p.native.List(ctx, opts)
}
func (p collectedPodClient) Delete(ctx context.Context, name string, opts meta.DeleteOptions) error {
	return p.native.Delete(ctx, name, opts)
}

func TestFinishedWorkflowCollectsPendingPodsBeforeWorkflowTTL(t *testing.T) {
	t.Parallel()
	for _, phase := range []wf.WorkflowPhase{wf.WorkflowSucceeded, wf.WorkflowFailed, wf.WorkflowError} {
		t.Run(string(phase), func(t *testing.T) {
			t.Parallel()
			collectPendingPods(t, phase)
		})
	}
}

func collectPendingPods(t *testing.T, phase wf.WorkflowPhase) {
	t.Helper()
	db, f, b, completed := collectionFixture(t)
	f.Object.DeletionTimestamp = nil
	f.Object.Status.Phase = phase
	f.Object.Status.FinishedAt = meta.NewTime(compositionClock())
	n := nativeNode("pending", ".pending", wf.NodePending, 1)
	n.Name = f.Object.Name + ".pending"
	n.FinishedAt = meta.Time{}
	f.Object.Status.Nodes[n.ID] = n
	pending := nativePod(f.Object, n, 0)
	pending.Status = core.PodStatus{Phase: core.PodPending}
	// This Pod is not represented in status.nodes at all.
	orphan := pending.DeepCopy()
	orphan.Name, orphan.UID = "unrecorded-pending", "unrecorded-uid"
	orphan.Annotations = map[string]string{"workflows.argoproj.io/node-id": "unrecorded"}
	foreign := pending.DeepCopy()
	foreign.Name, foreign.UID = "foreign-pending", "foreign-uid"
	foreign.OwnerReferences[0].UID = "another-workflow"
	kube := kubefake.NewClientset(completed, pending, orphan, foreign)
	pods := kube.CoreV1().Pods(b.Workflow.Namespace)
	logs, err := runlog.Open(t.Context(), t.TempDir(), 4096)
	compositionOK(t, err)
	logs.BindArchiveOwner(db)
	defer func() { compositionOK(t, logs.Close()) }()
	deletes := 0
	kube.PrependReactor("delete", "pods", func(a ktesting.Action) (bool, runtime.Object, error) {
		action := a.(ktesting.DeleteAction)
		r, err := db.Run(t.Context(), b.RunID)
		if err != nil || r.Status == stepmodel.RunQueued || r.Status == stepmodel.RunRunning {
			t.Error("Pod deletion preceded durable Finish", r.Status, err)
		}
		assertPodDeleteFenced(t, kube, action)
		if action.GetName() != pending.Name {
			archive, err := db.ArchiveState(t.Context(), b.RunID)
			if err != nil || archive.Handoff == nil {
				t.Error("log-bearing Pod deletion preceded archive handoff", err)
			}
		}
		deletes++
		return false, nil, nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	collected := false
	native := collectionNative{Workflows: f, collected: func(*wf.Workflow) { collected = true; cancel() }}
	r, err := db.Run(t.Context(), b.RunID)
	compositionOK(t, err)
	status := stepmodel.RunFailed
	if phase == wf.WorkflowSucceeded {
		status = stepmodel.RunPassed
	}
	compositionOK(t, db.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: status}))
	cache := &fake.Cache{WorkflowObject: f.Object, PodObjects: []*core.Pod{completed, pending, orphan, foreign}}
	client := collectedPodClient{Pods: &fake.Pods{}, native: pods}
	e := argojob.New(argojob.Config{Runs: db, Progress: db, Logs: logs, Workflows: native, Pods: client, Cache: cache, Now: compositionClock})
	cache.Changed(b.Workflow.Name)
	_ = e.Run(ctx)
	remaining, err := pods.List(t.Context(), meta.ListOptions{})
	compositionOK(t, err)
	if !collected || deletes != 3 || len(remaining.Items) != 1 || remaining.Items[0].UID != foreign.UID {
		t.Fatal("finished Workflow retained owned Pods or deleted a foreign Pod", collected, deletes, len(remaining.Items), ctx.Err())
	}
	assertCollectedPendingLogs(t, logs, b.RunID, string(pending.UID))
}

type failedCollectedPods struct {
	*fake.Pods
	failure string
}

func (p *failedCollectedPods) List(ctx context.Context, opts meta.ListOptions) (*core.PodList, error) {
	if p.failure == "list" {
		return nil, context.DeadlineExceeded
	}
	return p.Pods.List(ctx, opts)
}

func (p *failedCollectedPods) Delete(ctx context.Context, name string, opts meta.DeleteOptions) error {
	switch p.failure {
	case "delete":
		return context.DeadlineExceeded
	case "uid":
		p.Object.UID = "replacement"
	case "resourceVersion":
		p.Object.ResourceVersion = "replacement"
	}
	if err := p.Pods.Delete(ctx, name, opts); err != nil {
		return err
	}
	if p.failure == "reply" {
		return context.DeadlineExceeded
	}
	return nil
}

func TestCollectionPodDeleteFailureRetainsFinalizerAndReplays(t *testing.T) {
	t.Parallel()
	for _, failure := range []string{"list", "delete", "uid", "resourceVersion", "reply"} {
		t.Run(failure, func(t *testing.T) {
			t.Parallel()
			db, native, binding, pod := collectionFixture(t)
			client := &failedCollectedPods{Pods: &fake.Pods{Object: pod}, failure: failure}
			e := argojob.New(argojob.Config{Runs: db, Workflows: native, Pods: client})
			if err := argojob.ReleaseCollected(e, t.Context(), binding, native.Object.DeepCopy()); err == nil {
				t.Fatal("failed or stale Pod deletion released the Workflow")
			}
			if native.Patches != 0 {
				t.Fatal("failed Pod deletion released the archive guard", native.Patches)
			}
			if failure != "reply" && client.Object == nil {
				t.Fatal("refused deletion removed the physical Pod")
			}
			client.failure = ""
			compositionOK(t, argojob.ReleaseCollected(e, t.Context(), binding, native.Object.DeepCopy()))
			if native.Patches != 1 || client.Object != nil || client.Deletes != 1 {
				t.Fatal("cleanup retry did not settle once", native.Patches, client.Deletes, client.Object)
			}
		})
	}
}

func assertPodDeleteFenced(t *testing.T, kube *kubefake.Clientset, action ktesting.DeleteAction) {
	t.Helper()
	obj, err := kube.Tracker().Get(core.SchemeGroupVersion.WithResource("pods"), action.GetNamespace(), action.GetName())
	p := obj.(*core.Pod)
	compositionOK(t, err)
	opts := action.GetDeleteOptions()
	if opts.Preconditions == nil || opts.Preconditions.UID == nil || *opts.Preconditions.UID != p.UID || opts.Preconditions.ResourceVersion == nil || *opts.Preconditions.ResourceVersion != p.ResourceVersion {
		t.Error("Pod deletion was not fenced to the observed physical Pod", opts)
	}
}

func assertCollectedPendingLogs(t *testing.T, logs *runlog.Store, runID, podUID string) {
	t.Helper()
	entries, err := logs.Containers(t.Context(), runID)
	compositionOK(t, err)
	found := false
	for _, entry := range entries {
		if entry.PodUID == podUID && entry.State == runlog.Captured && entry.Reason == "no log: step never ran" {
			found = true
		}
	}
	if !found {
		t.Fatal("Pending Pod deletion lost its durable never-ran receipt", entries)
	}
	body, _, err := logs.Read(t.Context(), runID, runlog.ReadRequest{OwnOnly: true})
	if err != nil || string(body) != "container output\n" {
		t.Fatal("Pod cleanup lost completed logs", string(body), err)
	}
}
