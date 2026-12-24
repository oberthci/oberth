package argojob_test

import (
	"context"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

type otherRunsVolumeCache struct {
	*boundVolumeCache
	occupants  []*core.Pod
	unassigned []*core.Pod
	reads      []string
}

func (c *otherRunsVolumeCache) PodsOnNode(node string) []*core.Pod {
	c.reads = append(c.reads, node)
	return c.occupants
}

func (c *otherRunsVolumeCache) UnassignedPods() []*core.Pod { return c.unassigned }

// Binding becomes visible after the first cache read, whichever index is read first.
type bindingVolumeCache struct{ *otherRunsVolumeCache }

func (c *bindingVolumeCache) bind() {
	if len(c.unassigned) == 0 {
		return
	}
	peer := c.unassigned[0].DeepCopy()
	peer.Spec.NodeName = "small"
	c.occupants, c.unassigned = []*core.Pod{peer}, nil
}

func (c *bindingVolumeCache) PodsOnNode(node string) []*core.Pod {
	pods := c.otherRunsVolumeCache.PodsOnNode(node)
	c.bind()
	return pods
}

func (c *bindingVolumeCache) UnassignedPods() []*core.Pod {
	pods := c.otherRunsVolumeCache.UnassignedPods()
	c.bind()
	return pods
}

func TestPinnedVolumeObserverWaitsDuringBindingCacheRead(t *testing.T) {
	checkOtherRunVolumeWait(t, "binding event")
}

func TestPinnedVolumeObserverWaitsForOtherOberthRun(t *testing.T) {
	checkOtherRunVolumeWait(t, "running")
}

func TestPinnedVolumeObserverWaitsForUnknownPodInventory(t *testing.T) {
	checkOtherRunVolumeWait(t, "unknown")
}

func TestPinnedVolumeObserverWaitsForBindingOberthRun(t *testing.T) {
	checkOtherRunVolumeWait(t, "binding")
}

type unavailableVolumeCache struct{ *otherRunsVolumeCache }

func (unavailableVolumeCache) Healthy() bool { return false }

func checkOtherRunVolumeWait(t *testing.T, mode string) {
	t.Helper()
	c, native, b := observationFixture(t)
	owner := c.Runs.(*statefake.Runs)
	cache := configureBoundObserver(t, &c, native, true)
	cache.nodes[0].Status.Allocatable = core.ResourceList{core.ResourceMemory: resource.MustParse("9606Mi")}
	pending := cache.PodObjects[0]
	pending.Spec.Containers[0].Resources.Requests = core.ResourceList{core.ResourceMemory: resource.MustParse("9280Mi")}
	pending.Status.Conditions[0].Message = "0/2 nodes are available: 1 Insufficient memory, 1 node(s) didn't match PersistentVolume's node affinity."
	cache.PodObjects = cache.PodObjects[:1]
	other := nativeWorkflow()
	other.Name, other.UID = "another-run", "another-uid"
	peer := nativePod(other, nativeNode("peer", ".peer", wf.NodeRunning, 1), 0)
	peer.Spec.NodeName, peer.Status.Phase = "small", core.PodRunning
	occupancy := &otherRunsVolumeCache{boundVolumeCache: cache, occupants: []*core.Pod{peer}}
	c.Cache = occupancy
	if mode == "unknown" {
		occupancy.occupants = nil
		c.Cache = unavailableVolumeCache{occupancy}
	}
	if mode == "binding" || mode == "binding event" {
		peer.Spec.NodeName, peer.Status.Phase, peer.Status.Conditions = "", core.PodPending, nil
		occupancy.occupants, occupancy.unassigned = nil, []*core.Pod{peer}
	}
	if mode == "binding event" {
		c.Cache = &bindingVolumeCache{occupancy}
	}
	reports := 0
	c.Reporter = &reportSpy{FinishedFunc: func(_ context.Context, _ string, _ argojob.Observation) error { reports++; return nil }}
	observeBoundOnce(t, c, b.Workflow.Name)
	steps, err := owner.Steps(t.Context(), b.RunID)
	compositionOK(t, err)
	if mode != "unknown" && (len(occupancy.reads) != 1 || occupancy.reads[0] != "small") {
		t.Fatal("volume-node cache was not read", occupancy.reads)
	}
	if reports != 0 || native.Object.Spec.Shutdown != "" || len(steps) != 1 || steps[0].Status != stepmodel.StepQueued || steps[0].Diagnostic.ResourceWait == nil {
		t.Fatal("other run refused", reports, steps)
	}
}
