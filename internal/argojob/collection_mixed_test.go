package argojob_test

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	argoutil "github.com/argoproj/argo-workflows/v4/workflow/util"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	kubefake "k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func collectionContext(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	deadline, ok := t.Deadline()
	if !ok {
		t.Fatal("collection requires an outer test deadline")
	}
	// Let the real read limiter finish; reserve time for assertions and cleanup.
	return context.WithDeadline(t.Context(), deadline.Add(-5*time.Second))
}

func TestLR1957FinishedMainLogsSurviveRunningSidecar(t *testing.T) {
	for _, running := range []bool{false, true} {
		name := "all-terminated"
		if running {
			name = "running-sidecar"
		}
		t.Run(name, func(t *testing.T) {
			lr1957FinishedLogs(t, running)
		})
	}
}

func lr1957FinishedLogs(t *testing.T, running bool) {
	db, f, b, pod := collectionFixture(t)
	f.Object.DeletionTimestamp = nil
	f.Object.Status.Phase = wf.WorkflowFailed
	f.Object.Status.FinishedAt = meta.NewTime(compositionClock())
	n := f.Object.Status.Nodes["one"]
	n.Phase = wf.NodeFailed
	f.Object.Status.Nodes["one"] = n
	pod.Spec.Containers = []core.Container{{Name: "main"}, {Name: "wait"}}
	pod.Status.Phase = core.PodRunning
	pod.Status.ContainerStatuses = []core.ContainerStatus{
		{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 1}}},
		{Name: "wait", State: core.ContainerState{Running: &core.ContainerStateRunning{}}},
	}
	if !running {
		pod.Status.Phase = core.PodFailed
		pod.Status.ContainerStatuses[1].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{}}
	}
	kube := kubefake.NewClientset(pod)
	logs, err := runlog.Open(t.Context(), t.TempDir(), 4096)
	compositionOK(t, err)
	logs.BindArchiveOwner(db)
	defer func() { compositionOK(t, logs.Close()) }()
	r, err := db.Run(t.Context(), b.RunID)
	compositionOK(t, err)
	compositionOK(t, db.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunFailed}))
	ctx, cancel := collectionContext(t)
	defer cancel()
	collected := false
	native := collectionNative{Workflows: f, collected: func(*wf.Workflow) { collected = true; cancel() }}
	cache := &fake.Cache{WorkflowObject: f.Object, PodObjects: []*core.Pod{pod}}
	client := collectedPodClient{Pods: &fake.Pods{}, native: kube.CoreV1().Pods(b.Workflow.Namespace)}
	e := newTestExecutor(t, argojob.Config{Runs: db, Progress: db, Logs: logs, Workflows: native, Pods: client, Cache: cache, Now: compositionClock})
	cache.Changed(b.Workflow.Name)
	_ = e.Run(ctx)
	if !collected {
		t.Fatal("fixture did not finish collection", ctx.Err())
	}
	body, _, err := logs.Read(t.Context(), b.RunID, runlog.ReadRequest{OwnOnly: true})
	entries, _ := logs.Containers(t.Context(), b.RunID)
	if err != nil || string(body) != "container output\n" {
		t.Fatalf("available finished main output lost during cleanup: body=%q error=%v entries=%+v", body, err, entries)
	}
}

type snapshotCollectedPods struct {
	collectedPodClient
	t *testing.T
}

func (p snapshotCollectedPods) Logs(_ context.Context, _ string, opts core.PodLogOptions) (io.ReadCloser, error) {
	if opts.Follow {
		p.t.Error("collection opened an unbounded follow stream")
	}
	return io.NopCloser(strings.NewReader(opts.Container + " output\n")), nil
}

func TestCollectionCapturesEveryAvailableContainerBeforeDelete(t *testing.T) {
	for _, capturedMain := range []bool{false, true} {
		t.Run(fmt.Sprint("main-receipt-", capturedMain), func(t *testing.T) {
			db, f, b, pod := collectionFixture(t)
			f.Object.DeletionTimestamp = nil
			pod.Spec.InitContainers = []core.Container{{Name: "init"}}
			pod.Spec.Containers = []core.Container{{Name: "main"}, {Name: "wait"}, {Name: "unstarted"}}
			pod.Status.Phase = core.PodRunning
			pod.Status.InitContainerStatuses = []core.ContainerStatus{{Name: "init", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{}}}}
			pod.Status.ContainerStatuses[1].State = core.ContainerState{Running: &core.ContainerStateRunning{}}
			r, err := db.Run(t.Context(), b.RunID)
			compositionOK(t, err)
			compositionOK(t, db.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
			logs, err := runlog.Open(t.Context(), t.TempDir(), 4096)
			compositionOK(t, err)
			logs.BindArchiveOwner(db)
			defer func() { compositionOK(t, logs.Close()) }()
			if capturedMain {
				entry := runlog.ContainerLog{NodeID: "one", Step: "build", PodUID: string(pod.UID), PodName: pod.Name, Namespace: pod.Namespace, Container: "main", Main: true, FinalExit: new(0)}
				reservation, err := logs.ReserveFinal(t.Context(), b.RunID, entry)
				compositionOK(t, err)
				compositionOK(t, reservation.Capture(t.Context(), runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader("main output\n")), Complete: true}))
			}
			kube := kubefake.NewClientset(pod)
			deletes := 0
			kube.PrependReactor("delete", "pods", func(a ktesting.Action) (bool, runtime.Object, error) {
				assertAvailableContainerLogs(t, logs, b.RunID)
				assertPodDeleteFenced(t, kube, a.(ktesting.DeleteAction))
				deletes++
				return false, nil, nil
			})
			ctx, cancel := collectionContext(t)
			defer cancel()
			collected := false
			native := collectionNative{Workflows: f, collected: func(*wf.Workflow) { collected = true; cancel() }}
			cache := &fake.Cache{WorkflowObject: f.Object, PodObjects: []*core.Pod{pod}}
			client := snapshotCollectedPods{collectedPodClient{Pods: &fake.Pods{}, native: kube.CoreV1().Pods(pod.Namespace)}, t}
			e := newTestExecutor(t, argojob.Config{Runs: db, Progress: db, Logs: logs, Workflows: native, Pods: client, Cache: cache, Now: compositionClock})
			cache.Changed(b.Workflow.Name)
			_ = e.Run(ctx)
			if !collected || deletes != 1 {
				t.Fatal("mixed-state Pod did not finish archive and cleanup", collected, deletes, ctx.Err())
			}
			assertAvailableContainerLogs(t, logs, b.RunID)
			entries, err := logs.Containers(t.Context(), b.RunID)
			compositionOK(t, err)
			if len(entries) != 4 {
				t.Fatal("collection omitted a container receipt", entries)
			}
			for _, entry := range entries {
				if entry.State != runlog.Captured || (entry.Reason != "") != (entry.Container == "unstarted") {
					t.Fatal("available output became a missing-Pod gap", entry)
				}
			}
		})
	}
}

func assertAvailableContainerLogs(t *testing.T, logs *runlog.Store, id string) {
	t.Helper()
	for _, container := range []string{"init", "main", "wait"} {
		body, _, err := logs.Read(t.Context(), id, runlog.ReadRequest{Selector: runlog.Selector{Container: container}})
		if err != nil || string(body) != container+" output\n" {
			t.Errorf("Pod deletion preceded readable %s archive: body=%q error=%v", container, body, err)
		}
	}
}

func TestCollectionPreservesHeldAndAssistingPods(t *testing.T) {
	for _, assist := range []bool{false, true} {
		t.Run(fmt.Sprint("assist-", assist), func(t *testing.T) {
			f := liveResume(t)
			native := f.config.Workflows.(*fake.Workflows)
			stale := native.Object.DeepCopy()
			stale.Status.Phase = wf.WorkflowFailed
			e := newTestExecutor(t, f.config)
			if assist {
				compositionOK(t, e.HoldResume(t.Context(), f.request))
			}
			compositionOK(t, argojob.ReleaseCollected(e, t.Context(), f.request.Binding, stale))
			if f.pods.Deletes != 0 || native.Patches != 0 || f.pods.Object == nil {
				t.Fatal("stale final Workflow deleted a needed hold/assist Pod", f.pods.Deletes, native.Patches)
			}
			if !assist {
				compositionOK(t, e.HoldResume(t.Context(), f.request))
			}
			if f.dispatches != 1 {
				t.Fatal("collection prevented explicit assist dispatch", f.dispatches)
			}
		})
	}
}

func TestLR1957ColdPodCacheCapturesEveryAvailableContainerBeforeDelete(t *testing.T) {
	for _, capturedMain := range []bool{false, true} {
		t.Run(fmt.Sprint("main-receipt-", capturedMain), func(t *testing.T) {
			db, f, b, pod := collectionFixture(t)
			f.Object.DeletionTimestamp = nil
			n := f.Object.Status.Nodes["one"]
			pod.Name = argoutil.GeneratePodName(f.Object.Name, n.Name, argoutil.GetTemplateFromNode(n), n.ID, argoutil.GetWorkflowPodNameVersion(f.Object))
			pod.Spec.InitContainers = []core.Container{{Name: "init"}}
			pod.Spec.Containers = []core.Container{{Name: "main"}, {Name: "wait"}, {Name: "unstarted"}}
			pod.Status.Phase = core.PodRunning
			pod.Status.InitContainerStatuses = []core.ContainerStatus{{Name: "init", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{}}}}
			pod.Status.ContainerStatuses[1].State = core.ContainerState{Running: &core.ContainerStateRunning{}}
			r, err := db.Run(t.Context(), b.RunID)
			compositionOK(t, err)
			compositionOK(t, db.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
			logs, err := runlog.Open(t.Context(), t.TempDir(), 4096)
			compositionOK(t, err)
			logs.BindArchiveOwner(db)
			defer func() { compositionOK(t, logs.Close()) }()
			if capturedMain {
				entry := runlog.ContainerLog{NodeID: "one", Step: "build", PodUID: string(pod.UID), PodName: pod.Name, Namespace: pod.Namespace, Container: "main", Main: true, FinalExit: new(0)}
				reservation, err := logs.ReserveFinal(t.Context(), b.RunID, entry)
				compositionOK(t, err)
				compositionOK(t, reservation.Capture(t.Context(), runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader("main output\n")), Complete: true}))
			}
			kube := kubefake.NewClientset(pod)
			deletes := 0
			kube.PrependReactor("delete", "pods", func(a ktesting.Action) (bool, runtime.Object, error) {
				assertAvailableContainerLogs(t, logs, b.RunID)
				assertPodDeleteFenced(t, kube, a.(ktesting.DeleteAction))
				deletes++
				return false, nil, nil
			})
			ctx, cancel := collectionContext(t)
			defer cancel()
			collected := false
			native := collectionNative{Workflows: f, collected: func(*wf.Workflow) { collected = true; cancel() }}
			cache := &fake.Cache{WorkflowObject: f.Object, PodObjects: nil}
			client := snapshotCollectedPods{collectedPodClient{Pods: &fake.Pods{}, native: kube.CoreV1().Pods(pod.Namespace)}, t}
			e := newTestExecutor(t, argojob.Config{Runs: db, Progress: db, Logs: logs, Workflows: native, Pods: client, Cache: cache, Now: compositionClock})
			assertAvailableContainerSources(t, e, b, pod)

			cache.Changed(b.Workflow.Name)
			_ = e.Run(ctx)
			if !collected || deletes != 1 {
				t.Fatal("mixed-state Pod did not finish archive and cleanup", collected, deletes, ctx.Err())
			}
			assertAvailableContainerLogs(t, logs, b.RunID)
			entries, err := logs.Containers(t.Context(), b.RunID)
			compositionOK(t, err)
			if len(entries) != 4 {
				t.Fatal("collection omitted a container receipt", entries)
			}
			for _, entry := range entries {
				if entry.State != runlog.Captured || (entry.Reason != "") != (entry.Container == "unstarted") {
					t.Fatal("available output became a missing-Pod gap", entry)
				}
			}
		})
	}
}

func TestLR1957RestartingInitSidecarLogsSurviveCleanup(t *testing.T) {
	for _, capturedMain := range []bool{false, true} {
		t.Run(fmt.Sprint("main-receipt-", capturedMain), func(t *testing.T) {
			db, f, b, pod := collectionFixture(t)
			f.Object.DeletionTimestamp = nil
			pod.Spec.InitContainers = []core.Container{{Name: "init", RestartPolicy: new(core.ContainerRestartPolicyAlways)}}
			pod.Spec.Containers = []core.Container{{Name: "main"}, {Name: "wait"}, {Name: "unstarted"}}
			pod.Status.Phase = core.PodRunning
			pod.Status.InitContainerStatuses = []core.ContainerStatus{{Name: "init", RestartCount: 1, State: core.ContainerState{Waiting: &core.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}, LastTerminationState: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 1, ContainerID: "containerd://terminated-init"}}}}
			pod.Status.ContainerStatuses[1].State = core.ContainerState{Running: &core.ContainerStateRunning{}}
			r, err := db.Run(t.Context(), b.RunID)
			compositionOK(t, err)
			compositionOK(t, db.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
			logs, err := runlog.Open(t.Context(), t.TempDir(), 4096)
			compositionOK(t, err)
			logs.BindArchiveOwner(db)
			defer func() { compositionOK(t, logs.Close()) }()
			if capturedMain {
				entry := runlog.ContainerLog{NodeID: "one", Step: "build", PodUID: string(pod.UID), PodName: pod.Name, Namespace: pod.Namespace, Container: "main", Main: true, FinalExit: new(0)}
				reservation, err := logs.ReserveFinal(t.Context(), b.RunID, entry)
				compositionOK(t, err)
				compositionOK(t, reservation.Capture(t.Context(), runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader("main output\n")), Complete: true}))
			}
			kube := kubefake.NewClientset(pod)
			deletes := 0
			kube.PrependReactor("delete", "pods", func(a ktesting.Action) (bool, runtime.Object, error) {
				assertAvailableContainerLogs(t, logs, b.RunID)
				assertPodDeleteFenced(t, kube, a.(ktesting.DeleteAction))
				deletes++
				return false, nil, nil
			})
			ctx, cancel := collectionContext(t)
			defer cancel()
			collected := false
			native := collectionNative{Workflows: f, collected: func(*wf.Workflow) { collected = true; cancel() }}
			cache := &fake.Cache{WorkflowObject: f.Object, PodObjects: []*core.Pod{pod}}
			client := snapshotCollectedPods{collectedPodClient{Pods: &fake.Pods{}, native: kube.CoreV1().Pods(pod.Namespace)}, t}
			e := newTestExecutor(t, argojob.Config{Runs: db, Progress: db, Logs: logs, Workflows: native, Pods: client, Cache: cache, Now: compositionClock})
			assertAvailableContainerSources(t, e, b, pod)

			cache.Changed(b.Workflow.Name)
			_ = e.Run(ctx)
			if !collected || deletes != 1 {
				t.Fatal("mixed-state Pod did not finish archive and cleanup", collected, deletes, ctx.Err())
			}
			assertAvailableContainerLogs(t, logs, b.RunID)
			entries, err := logs.Containers(t.Context(), b.RunID)
			compositionOK(t, err)
			if len(entries) != 4 {
				t.Fatal("collection omitted a container receipt", entries)
			}
			for _, entry := range entries {
				if entry.State != runlog.Captured || (entry.Reason != "") != (entry.Container == "unstarted") {
					t.Fatal("available output became a missing-Pod gap", entry)
				}
			}
		})
	}
}

func assertAvailableContainerSources(t *testing.T, e *argojob.Executor, b nativebinding.RunBinding, pod *core.Pod) {
	t.Helper()
	for _, container := range []string{"init", "main", "wait"} {
		stream, err := e.OpenLog(t.Context(), b, runlog.ContainerLog{NodeID: "one", PodUID: string(pod.UID), PodName: pod.Name, Namespace: pod.Namespace, Container: container}, false)
		compositionOK(t, err)
		body, err := io.ReadAll(stream)
		compositionOK(t, err)
		compositionOK(t, stream.Close())
		if string(body) != container+" output\n" {
			t.Fatalf("preflight source %s is unreadable: %q", container, body)
		}
	}
}
