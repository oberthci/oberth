package argojob_test

import (
	"context"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/testwait"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	kubefake "k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestCollectionArchivesUnrecordedPodBeforeDelete(t *testing.T) {
	db, f, b, pod := collectionFixture(t)
	f.Object.DeletionTimestamp = nil
	f.Object.Status.Phase = wf.WorkflowFailed
	pod.Spec.Containers = []core.Container{{Name: "main"}, {Name: "wait"}}
	pod.Status.Phase = core.PodFailed
	orphan := pod.DeepCopy()
	orphan.Name, orphan.UID = "readable-orphan", "readable-orphan-uid"
	orphan.Annotations["workflows.argoproj.io/node-id"] = "unrecorded"
	orphan.Annotations["workflows.argoproj.io/node-name"] = f.Object.Name + ".unrecorded"
	logs, err := runlog.Open(t.Context(), t.TempDir(), 4096)
	compositionOK(t, err)
	logs.BindArchiveOwner(db)
	defer func() { compositionOK(t, logs.Close()) }()
	r, err := db.Run(t.Context(), b.RunID)
	compositionOK(t, err)
	compositionOK(t, db.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunFailed}))
	kube := kubefake.NewClientset(pod, orphan)
	deletes := 0
	kube.PrependReactor("delete", "pods", func(a ktesting.Action) (bool, runtime.Object, error) {
		assertPodDeleteFenced(t, kube, a.(ktesting.DeleteAction))
		if a.(ktesting.DeleteAction).GetName() == orphan.Name {
			assertUnrecordedPodArchived(t, logs, b.RunID, orphan)
		}
		deletes++
		return false, nil, nil
	})
	ctx, cancel := testwait.Collection(t)
	defer cancel()
	collected := false
	native := collectionNative{Workflows: f, collected: func(*wf.Workflow) { collected = true; cancel() }}
	// The native list must find this source even when the informer missed it.
	cache := &fake.Cache{WorkflowObject: f.Object, PodObjects: []*core.Pod{pod}}
	client := snapshotCollectedPods{collectedPodClient{Pods: &fake.Pods{}, native: kube.CoreV1().Pods(pod.Namespace)}, t}
	e := newTestExecutor(t, argojob.Config{Runs: db, Progress: db, Logs: logs, Workflows: native, Pods: client, Cache: cache, Now: compositionClock})
	if stream, err := e.OpenLog(t.Context(), b, runlog.ContainerLog{NodeID: "unrecorded", PodUID: string(orphan.UID), PodName: orphan.Name, Namespace: orphan.Namespace, Container: "main"}, false); err == nil {
		_ = stream.Close()
		t.Fatal("public live log read accepted a missing Workflow node")
	}
	cache.Changed(b.Workflow.Name)
	_ = e.Run(ctx)
	if !collected || deletes != 2 {
		t.Fatal("fixture did not finish archive and cleanup", collected, deletes, ctx.Err())
	}
}

func TestCollectionKeepsUnarchivedUnrecordedPod(t *testing.T) {
	for _, missing := range []string{"receipt", "node-name"} {
		t.Run(missing, func(t *testing.T) {
			db, native, binding, pod := collectionFixture(t)
			pod.Annotations["workflows.argoproj.io/node-id"] = "unrecorded"
			if missing == "node-name" {
				delete(pod.Annotations, "workflows.argoproj.io/node-name")
			}
			client := &fake.Pods{Object: pod}
			e := newTestExecutor(t, argojob.Config{Runs: db, Workflows: native, Pods: client, Logs: fake.Logs{ArchiveFunc: func(context.Context, string, []runlog.ContainerLog) (bool, error) { return false, nil }}})
			if err := argojob.ReleaseCollected(e, t.Context(), binding, native.Object.DeepCopy()); err == nil {
				t.Fatal("unrecorded Pod without archive proof authorized cleanup")
			}
			if client.Deletes != 0 || native.Patches != 0 || client.Object == nil {
				t.Fatal("unrecorded source or its archive guard was removed", client.Deletes, native.Patches)
			}
		})
	}
}

func assertUnrecordedPodArchived(t *testing.T, logs *runlog.Store, runID string, orphan *core.Pod) {
	t.Helper()
	entries, err := logs.Containers(t.Context(), runID)
	compositionOK(t, err)
	for _, container := range []string{"main", "wait"} {
		found := false
		for _, entry := range entries {
			if entry.PodUID == string(orphan.UID) && entry.Container == container && entry.State == runlog.Captured && entry.Reason == "" {
				found = true
				if entry.Main || entry.Step != "" {
					t.Error("unrecorded output acquired authored attribution", entry)
				}
			}
		}
		if !found {
			t.Errorf("deleted readable orphan/%s without captured receipt: %+v", container, entries)
		}
		body, _, err := logs.Read(t.Context(), runID, runlog.ReadRequest{Selector: runlog.Selector{NodeID: "unrecorded", Container: container}})
		if err != nil || string(body) != container+" output\n" {
			t.Errorf("unrecorded %s output unavailable before deletion: %q, %v", container, body, err)
		}
	}
}
