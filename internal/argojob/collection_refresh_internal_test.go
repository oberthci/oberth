package argojob

import (
	"testing"

	"github.com/oberthci/oberth/internal/runlog"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type refreshedCollectionCache struct {
	Cache
	pod *core.Pod
}

func (c *refreshedCollectionCache) Pods(string) []*core.Pod { return []*core.Pod{c.pod} }

func TestCollectionUsesRefreshedFailedPod(t *testing.T) {
	s, _, kube := pendingCollectionScan(t, "pending")
	e, w, p := s.executor, s.workflow, s.pods[0]
	p.Status.Phase = core.PodFailed
	p.Spec.Containers = []core.Container{{Name: "main"}, {Name: "wait"}}
	p.Status.ContainerStatuses = []core.ContainerStatus{
		{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{}}},
		{Name: "wait", State: core.ContainerState{Waiting: &core.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}},
	}
	if _, err := kube.CoreV1().Pods(p.Namespace).Update(t.Context(), p.DeepCopy(), meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	cache := &refreshedCollectionCache{pod: p}
	e.config.Cache = cache
	e.config.Logs = &pacingLogs{entries: map[string][]runlog.ContainerLog{}}
	tr := &tracking{binding: s.binding}
	if _, _, err := e.collectionSources(t.Context(), tr, w); err != nil {
		t.Fatal(err)
	}
	cache.pod = p.DeepCopy()
	cache.pod.ResourceVersion = "new-cache-version"
	cache.pod.Status.ContainerStatuses[1].LastTerminationState = core.ContainerState{Terminated: &core.ContainerStateTerminated{ContainerID: "containerd://last", ExitCode: 1}}
	if _, err := kube.CoreV1().Pods(p.Namespace).Update(t.Context(), cache.pod.DeepCopy(), meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	entries, _, err := e.collectionSources(t.Context(), tr, w)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Container == "wait" {
			return
		}
	}
	t.Fatalf("retained failed Pod hid newer last-termination source: %+v", entries)
}
