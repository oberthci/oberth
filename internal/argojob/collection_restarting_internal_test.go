package argojob

import (
	"errors"
	"fmt"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/runlog"
	core "k8s.io/api/core/v1"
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
