package argojob

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/runlog"
	"golang.org/x/time/rate"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	kubefake "k8s.io/client-go/kubernetes/fake"
)

type neverRanLogs struct {
	LogStore
	entries []runlog.ContainerLog
}

func (l *neverRanLogs) RecordGap(_ context.Context, _ string, e runlog.ContainerLog, g runlog.Gap) error {
	e.Reason = string(g.Reason)
	e.State = runlog.Captured
	l.entries = append(l.entries, e)
	return nil
}

func TestTerminalPendingPodArchivesWithoutWaitingForPodCompletion(t *testing.T) {
	for _, tc := range []struct {
		live    string
		deletes int
		gap     runlog.GapReason
		refused bool
	}{{"pending", 1, runlog.NotRun, false}, {"absent", 0, runlog.PodMissing, false}, {"scheduled", 1, runlog.PodMissing, false}, {"initializing", 0, "", true}, {"running", 1, runlog.PodMissing, false}, {"completed", 0, "", true}, {"replaced", 0, "", true}, {"workflow-absent", 0, "", true}} {
		t.Run(tc.live, func(t *testing.T) {
			s, logs, kube := pendingCollectionScan(t, tc.live)
			err := s.node(t.Context(), s.workflow.Status.Nodes["n"])
			if (err != nil) != tc.refused {
				t.Fatal("terminal Pending Pod settlement differed", err)
			}
			deletes := collectionPodDeleteCount(kube)
			if deletes != tc.deletes {
				t.Fatal("stale Pending cache authorized deletion or terminal Pod remained", deletes)
			}
			count := 0
			if tc.gap != "" {
				count = 1
			}
			if len(logs.entries) != count {
				t.Fatal("never-ran claim differed", logs.entries)
			}
			if count > 0 && logs.entries[0].Reason != string(tc.gap) {
				t.Fatal("lost receipt did not recover conservatively", logs.entries)
			}
		})
	}
}

func pendingCollectionScan(t *testing.T, live string) (*collectionScan, *neverRanLogs, *kubefake.Clientset) {
	t.Helper()
	e, tr, native, _ := reviewR2Executor(t, &reviewR2Reporter{})
	t.Cleanup(e.collector.queue.ShutDown)
	w := native.w
	w.Status.Phase = wf.WorkflowFailed
	n := w.Status.Nodes["n"]
	n.Phase = wf.NodePending
	w.Status.Nodes[n.ID] = n
	p := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: "pending-pod", Namespace: w.Namespace, UID: "pending-uid", ResourceVersion: "1", Labels: map[string]string{"workflows.argoproj.io/workflow": w.Name}, Annotations: map[string]string{"workflows.argoproj.io/node-id": n.ID, "workflows.argoproj.io/node-name": n.Name}, OwnerReferences: []meta.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow", Name: w.Name, UID: w.UID, Controller: new(true)}}}, Spec: core.PodSpec{Containers: []core.Container{{Name: "main"}}}, Status: core.PodStatus{Phase: core.PodPending}}
	kube := kubefake.NewClientset()
	changed := p.DeepCopy()
	switch live {
	case "scheduled":
		changed.Spec.NodeName = "node"
	case "initializing":
		changed.Spec.NodeName = "node"
		changed.Status.InitContainerStatuses = []core.ContainerStatus{{Name: "init", State: core.ContainerState{Running: &core.ContainerStateRunning{}}}}
	case "running":
		changed.Status.Phase = core.PodRunning
	case "completed":
		changed.Status.Phase = core.PodSucceeded
		changed.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{}}}}
	case "replaced":
		changed.UID = "replacement-uid"
	}
	if live != "absent" {
		_, err := kube.CoreV1().Pods(w.Namespace).Create(t.Context(), changed, meta.CreateOptions{})
		if err != nil {
			t.Fatal(err)
		}
	}
	logs := &neverRanLogs{}
	e.config.Pods, e.config.Logs = ttlPods{kube: kube}, logs
	if live == "workflow-absent" {
		e.config.Workflows = absentArchiveWorkflow{}
	}
	e.collectionReads = rate.NewLimiter(rate.Inf, 1)
	s := &collectionScan{executor: e, binding: tr.binding, workflow: w, pods: []*core.Pod{p}, paths: indexPaths(w), old: map[string][]runlog.ContainerLog{}}
	return s, logs, kube
}

func TestPendingPodCollectionSpreadsStaleCacheBacklog(t *testing.T) {
	s, logs, kube := pendingCollectionScan(t, "pending")
	original := s.pods[0]
	n := s.workflow.Status.Nodes["n"]
	nodes := []wf.NodeStatus{n}
	for i := 1; i < 10; i++ {
		next := n
		next.ID, next.Name = fmt.Sprint("n", i), fmt.Sprint("run.step", i)
		s.workflow.Status.Nodes[next.ID] = next
		nodes = append(nodes, next)
		p := original.DeepCopy()
		p.Name, p.UID = next.ID, types.UID(next.ID)
		p.Annotations["workflows.argoproj.io/node-id"], p.Annotations["workflows.argoproj.io/node-name"] = next.ID, next.Name
		s.pods = append(s.pods, p)
		if _, err := kube.CoreV1().Pods(p.Namespace).Create(t.Context(), p, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	s.paths = indexPaths(s.workflow)
	for range 2 {
		pendingCollectionPass(t, s, nodes)
	}
	remaining, err := kube.CoreV1().Pods(original.Namespace).List(t.Context(), meta.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(remaining.Items) != 0 || len(logs.entries) != 10 || collectionPodDeleteCount(kube) != 10 {
		t.Fatal("stale cached Pending Pods prevented collection progress", len(remaining.Items), len(logs.entries))
	}
}

func collectionPodDeleteCount(kube *kubefake.Clientset) int {
	count := 0
	for _, a := range kube.Actions() {
		if a.GetVerb() == "delete" {
			count++
		}
	}
	return count
}

func pendingCollectionPass(t *testing.T, s *collectionScan, nodes []wf.NodeStatus) {
	t.Helper()
	s.reads = 0
	s.old = map[string][]runlog.ContainerLog{}
	for _, e := range s.executor.config.Logs.(*neverRanLogs).entries {
		s.old[e.NodeID] = append(s.old[e.NodeID], e)
	}
	for _, n := range nodes {
		err := s.node(t.Context(), n)
		if errors.Is(err, errCollectionPending) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if s.reads > collectionBatch {
		t.Fatal("Pending reads bypassed the collection pass budget", s.reads)
	}
}

func TestCapturedMainDoesNotSkipOtherContainers(t *testing.T) {
	s, _, _ := pendingCollectionScan(t, "pending")
	n := s.workflow.Status.Nodes["n"]
	n.Phase = wf.NodeSucceeded
	p := s.pods[0]
	p.Spec.Containers = append(p.Spec.Containers, core.Container{Name: "wait"})
	p.Status.Phase = core.PodSucceeded
	p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{}}}, {Name: "wait", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{}}}}
	s.old[n.ID] = []runlog.ContainerLog{{NodeID: n.ID, PodUID: string(p.UID), Container: "main", State: runlog.Captured}}
	if err := s.node(t.Context(), n); err != nil {
		t.Fatal(err)
	}
	if len(s.entries) != 2 || s.entries[1].Container != "wait" {
		t.Fatal("a partial receipt skipped another completed container", s.entries)
	}
}

func (l *neverRanLogs) Archived(_ context.Context, _ string, entries []runlog.ContainerLog) (bool, error) {
	for _, entry := range entries {
		if !slices.ContainsFunc(l.entries, func(old runlog.ContainerLog) bool {
			return old.PodUID == entry.PodUID && old.Container == entry.Container
		}) {
			return false, nil
		}
	}
	return true, nil
}

func TestUnfinishedPodCollectionRechecksLiveWorkflow(t *testing.T) {
	s, logs, kube := pendingCollectionScan(t, "pending")
	live := s.workflow
	s.workflow = live.DeepCopy()
	live.Status.Phase = wf.WorkflowRunning
	if err := s.node(t.Context(), s.workflow.Status.Nodes["n"]); !errors.Is(err, errArchivePending) {
		t.Fatal("stale terminal source authorized unfinished Pod cleanup", err)
	}
	if collectionPodDeleteCount(kube) != 0 || len(logs.entries) != 0 {
		t.Fatal("live Workflow lost its Pod or acquired final gap receipts", logs.entries)
	}
}

func TestCapturedMainDoesNotSkipRunningContainers(t *testing.T) {
	s, logs, kube := pendingCollectionScan(t, "pending")
	n := s.workflow.Status.Nodes["n"]
	p := s.pods[0]
	p.Spec.Containers = append(p.Spec.Containers, core.Container{Name: "wait"})
	p.Status.Phase = core.PodRunning
	p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{}}}, {Name: "wait", State: core.ContainerState{Running: &core.ContainerStateRunning{}}}}
	if _, err := kube.CoreV1().Pods(p.Namespace).Update(t.Context(), p, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	logs.entries = []runlog.ContainerLog{{NodeID: n.ID, PodUID: string(p.UID), Container: "main", State: runlog.Captured}}
	s.old[n.ID] = slices.Clone(logs.entries)
	if err := s.node(t.Context(), n); !errors.Is(err, errArchivePending) {
		t.Fatal("a captured main receipt hid the running sidecar", err)
	}
	if collectionPodDeleteCount(kube) != 0 || len(logs.entries) != 1 {
		t.Fatal("uncaptured running-container source was removed", logs.entries)
	}
}
