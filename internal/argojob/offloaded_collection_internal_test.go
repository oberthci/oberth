package argojob

import (
	"github.com/oberthci/oberth/internal/runlog"
	"io"
	core "k8s.io/api/core/v1"
	"testing"
)

func TestI1984ReviewOffloadedTerminalDiagnosticLogs(t *testing.T) {
	scan, _, _ := pendingCollectionScan(t, "completed")
	scan.workflow.Status.Nodes = nil
	scan.workflow.Status.OffloadNodeStatusVersion = "snapshot-1"
	pod := scan.pods[0]
	pod.Status.Phase = core.PodSucceeded
	pod.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{}}}}
	pods := &unrecordedLogPods{pod: pod}
	scan.executor.config.Pods = pods
	entry := runlog.ContainerLog{NodeID: pod.Annotations["workflows.argoproj.io/node-id"], PodUID: string(pod.UID), PodName: pod.Name, Namespace: pod.Namespace, Container: "main"}
	stream, err := scan.executor.openLog(t.Context(), scan.binding, entry, logReadOptions{collection: true})
	if err != nil {
		t.Fatal("owned terminal diagnostic logs must remain collectable without the offloaded graph:", err)
	}
	defer stream.Close()
	body, err := io.ReadAll(stream)
	if err != nil || string(body) != "diagnostic output\n" {
		t.Fatalf("capture = %q, %v", body, err)
	}
}
