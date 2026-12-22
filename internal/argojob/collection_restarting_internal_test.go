package argojob

import (
	"errors"
	"fmt"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	argoutil "github.com/argoproj/argo-workflows/v4/workflow/util"
	"github.com/oberthci/oberth/internal/runlog"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func TestFailedPodCollectionRequiresLastTerminationArchive(t *testing.T) {
	for _, sourceID := range []string{"", "containerd://previous"} {
		t.Run(fmt.Sprint("readable-", sourceID != ""), func(t *testing.T) {
			s, logs, kube := pendingCollectionScan(t, "pending")
			n, p := s.workflow.Status.Nodes["n"], s.pods[0]
			p.Status.Phase = core.PodFailed
			p.Spec.InitContainers = []core.Container{{Name: "init", RestartPolicy: new(core.ContainerRestartPolicyAlways)}}
			p.Status.InitContainerStatuses = []core.ContainerStatus{restartingLogStatus(sourceID)}
			p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{}}}}
			if _, err := kube.CoreV1().Pods(p.Namespace).Update(t.Context(), p.DeepCopy(), meta.UpdateOptions{}); err != nil {
				t.Fatal(err)
			}
			logs.entries = []runlog.ContainerLog{{NodeID: n.ID, PodUID: string(p.UID), Container: "main", State: runlog.Captured}}
			s.old[n.ID] = logs.entries
			if err := s.node(t.Context(), n); err != nil {
				t.Fatal(err)
			}
			pending := errors.Is(s.executor.archivedEntries(t.Context(), s.binding, s.entries), errArchivePending)
			if pending != (sourceID != "") {
				t.Fatal("failed Pod handoff ignored readable last-termination output", s.entries)
			}
			for _, entry := range s.entries {
				if entry.Container == "init" && entry.FinalExit != nil {
					t.Fatal("last-termination snapshot claimed a final exit", entry)
				}
			}
			if collectionPodDeleteCount(kube) != 0 {
				t.Fatal("source removed before handoff")
			}
		})
	}
}

func TestEarlyCollectionDefersWhenLivePodStillRuns(t *testing.T) {
	for _, waiting := range []bool{false, true} {
		s, logs, kube := pendingCollectionScan(t, "running")
		p := s.pods[0]
		p.Status.Phase = core.PodFailed
		p.Spec.Containers = append(p.Spec.Containers, core.Container{Name: "unstarted"})
		p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 1}}}}
		if waiting {
			p.Status.ContainerStatuses = append(p.Status.ContainerStatuses, core.ContainerStatus{Name: "unstarted", State: core.ContainerState{Waiting: &core.ContainerStateWaiting{}}})
		}
		if err := s.node(t.Context(), s.workflow.Status.Nodes["n"]); !errors.Is(err, errCollectionPending) {
			t.Fatal("terminal cache bypassed the unfinished live Pod", err)
		}
		if collectionPodDeleteCount(kube) != 0 {
			t.Fatal("unfinished live Pod deleted during early handoff")
		}
		if len(logs.entries) != 0 {
			t.Fatal("stale failed snapshot closed a live log source", logs.entries)
		}
	}
}

// A kubelet-rejected Pod is Failed without container statuses. Collection
// settles it on the first pass instead of deferring it forever.
func TestRejectedFailedPodSettlesCollection(t *testing.T) {
	s, logs, kube := pendingCollectionScan(t, "pending")
	p := s.pods[0]
	p.Status.Phase, p.Status.Reason = core.PodFailed, "OutOfcpu"
	live, err := kube.CoreV1().Pods(p.Namespace).Get(t.Context(), p.Name, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	live.Status.Phase, live.Status.Reason = core.PodFailed, "OutOfcpu"
	if _, err := kube.CoreV1().Pods(p.Namespace).Update(t.Context(), live, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := s.node(t.Context(), s.workflow.Status.Nodes["n"]); err != nil {
		t.Fatal("rejected Failed Pod left collection pending:", err)
	}
	if len(logs.entries) != 1 || logs.entries[0].Reason != string(runlog.PodMissing) || collectionPodDeleteCount(kube) != 1 {
		t.Fatal("rejected Failed Pod settlement differed", logs.entries, collectionPodDeleteCount(kube))
	}
}

func TestRestartingLogsWaitForFinalCollection(t *testing.T) {
	s, _, _ := pendingCollectionScan(t, "pending")
	logs, err := runlog.Open(t.Context(), t.TempDir(), 4096)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := logs.Close(); err != nil {
			t.Fatal(err)
		}
	})
	e := s.executor
	e.config.Logs = logs
	p := s.pods[0]
	p.Status.InitContainerStatuses = []core.ContainerStatus{restartingLogStatus("containerd://previous")}
	tr := &tracking{binding: s.binding, archiveOnly: true, captures: map[string]bool{}}
	e.tracked[s.workflow.Name] = tr
	s.workflow.Status.Phase = wf.WorkflowRunning
	e.capture(t.Context(), tr, s.workflow, s.pods)
	if len(tr.pending) != 0 {
		t.Fatal("live Workflow finalized a restarting container's output", tr.pending)
	}
	s.workflow.Status.Phase = wf.WorkflowFailed
	e.capture(t.Context(), tr, s.workflow, s.pods)
	entries := tr.pending["build"].entries
	if len(entries) != 1 || entries[0].Container != "init" || entries[0].FinalExit != nil {
		t.Fatal("final collection omitted the last-termination snapshot or claimed its final exit", entries)
	}
}

func restartingLogStatus(id string) core.ContainerStatus {
	return core.ContainerStatus{Name: "init", RestartCount: 1, State: core.ContainerState{Waiting: &core.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}, LastTerminationState: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 1, ContainerID: id}}}
}

func TestColdPodCacheCollectionMakesBoundedProgress(t *testing.T) {
	s, _, kube := pendingCollectionScan(t, "pending")
	e, w := s.executor, s.workflow
	n, original := w.Status.Nodes["n"], s.pods[0]
	w.Status.Nodes = wf.Nodes{}
	logs := &pacingLogs{entries: map[string][]runlog.ContainerLog{}}
	e.config.Logs, e.config.Cache = logs, pacingCache{}
	for i := range 10 {
		next := n
		next.ID, next.Name, next.Phase = fmt.Sprint("n", i), fmt.Sprint("run.build", i), wf.NodeSucceeded
		w.Status.Nodes[next.ID] = next
		p := original.DeepCopy()
		p.Name = argoutil.GeneratePodName(w.Name, next.Name, argoutil.GetTemplateFromNode(next), next.ID, argoutil.GetWorkflowPodNameVersion(w))
		p.UID = types.UID(next.ID)
		p.Annotations["workflows.argoproj.io/node-id"], p.Annotations["workflows.argoproj.io/node-name"] = next.ID, next.Name
		p.Spec.Containers = []core.Container{{Name: "main"}, {Name: "wait"}}
		p.Status.Phase = core.PodSucceeded
		for _, c := range p.Spec.Containers {
			p.Status.ContainerStatuses = append(p.Status.ContainerStatuses, core.ContainerStatus{Name: c.Name, State: core.ContainerState{Terminated: &core.ContainerStateTerminated{}}})
			logs.entries[s.binding.RunID] = append(logs.entries[s.binding.RunID], runlog.ContainerLog{NodeID: next.ID, PodUID: string(p.UID), Container: c.Name, State: runlog.Captured})
		}
		if _, err := kube.CoreV1().Pods(w.Namespace).Create(t.Context(), p, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	tr := &tracking{binding: s.binding}
	if _, _, err := e.collectionSources(t.Context(), tr, w); !errors.Is(err, errCollectionPending) {
		t.Fatal("cold lookup exceeded its first-pass budget", err)
	}
	entries, _, err := e.collectionSources(t.Context(), tr, w)
	if err != nil || len(entries) != 20 {
		t.Fatal("cold lookup repeated completed work instead of advancing", len(entries), err)
	}
	reads := 0
	for _, a := range kube.Actions() {
		if a.GetVerb() == "get" {
			reads++
		}
	}
	if reads != 10 {
		t.Fatal("cold lookup repeated a verified native read", reads)
	}
}

func TestCollectionRefreshesRetainedUnfinishedPod(t *testing.T) {
	s, _, _ := pendingCollectionScan(t, "completed")
	n := s.workflow.Status.Nodes["n"]
	if err := s.node(t.Context(), n); !errors.Is(err, errCollectionPending) {
		t.Fatal("finished live Pod did not defer stale unfinished source", err)
	}
	if err := s.node(t.Context(), n); err != nil || len(s.entries) != 1 || s.entries[0].FinalExit == nil {
		t.Fatal("collection retained a stale unfinished Pod after its live refresh", err, s.entries)
	}
}
