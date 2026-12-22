package argojob

import (
	"errors"
	"testing"

	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	kubefake "k8s.io/client-go/kubernetes/fake"
)

func TestCollectionRechecksWaitingPodAfterCacheRefresh(t *testing.T) {
	s, logs, kube := pendingCollectionScan(t, "running")
	p := s.pods[0]
	p.Status.Phase = core.PodFailed
	p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 1}}}}
	n := s.workflow.Status.Nodes["n"]
	if err := s.node(t.Context(), n); err != nil {
		t.Fatal(err)
	}
	// A newer informer snapshot must not inherit the previous lookup's trust.
	stale := p.DeepCopy()
	stale.ResourceVersion = "new-cache-version"
	stale.Status.ContainerStatuses[0].State = core.ContainerState{Waiting: &core.ContainerStateWaiting{}}
	s.pods = []*core.Pod{stale}
	for range 2 {
		if err := s.node(t.Context(), n); !errors.Is(err, errCollectionPending) {
			t.Fatal("refreshed Waiting snapshot bypassed the running live Pod", err)
		}
	}
	if len(logs.entries) != 0 || collectionPodDeleteCount(kube) != 0 {
		t.Fatal("stale snapshot closed or deleted a live source", logs.entries)
	}
}

func TestCollectionUnreadableSourceNeedsLogStore(t *testing.T) {
	s, _, kube := pendingCollectionScan(t, "pending")
	p := s.pods[0]
	p.Status.Phase = core.PodFailed
	p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Waiting: &core.ContainerStateWaiting{}}}}
	updateCollectionPod(t, kube, p)
	s.executor.config.Logs = nil
	if err := s.node(t.Context(), s.workflow.Status.Nodes["n"]); !errors.Is(err, errArchivePending) {
		t.Fatal("unavailable log store permitted collection", err)
	}
	if collectionPodDeleteCount(kube) != 0 {
		t.Fatal("source deleted without durable log settlement")
	}
}

func updateCollectionPod(t *testing.T, kube *kubefake.Clientset, p *core.Pod) {
	t.Helper()
	if _, err := kube.CoreV1().Pods(p.Namespace).Update(t.Context(), p.DeepCopy(), meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
}
