package argojob_test

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestPinnedVolumeWaitsForSchedulerAfterPeerRelease(t *testing.T) {
	for _, phase := range []core.PodPhase{core.PodSucceeded, core.PodFailed} {
		for _, timing := range []string{"before", "equal", "after", "unknown", "deleting", "init", "sidecar", "condition unknown"} {
			t.Run(string(phase)+"/"+timing, func(t *testing.T) {
				in := peerReleaseProjection(phase, timing)
				out := project(t, in)
				if timing == "before" {
					assertExternalPinnedFailure(t, out)
				} else {
					reviewAssertWaits(t, in)
				}
			})
		}
	}
}

func finishedPeerContainer(name string, at int64) core.ContainerStatus {
	end := &core.ContainerStateTerminated{FinishedAt: meta.NewTime(time.Unix(at, 0))}
	return core.ContainerStatus{Name: name, State: core.ContainerState{Terminated: end}}
}

func peerReleaseProjection(phase core.PodPhase, timing string) argojob.Projection {
	in := pinnedOccupantProjection("same run")
	pending, peer := in.Pods[0], in.Pods[1]
	pending.Status.Conditions[0].LastTransitionTime = meta.NewTime(time.Unix(100, 0))
	peer.Status.Phase = phase
	end := int64(200)
	if timing == "before" {
		end = 99
	}
	if timing == "equal" {
		end = 100
	}
	peer.Spec.Containers = []core.Container{{Name: "main"}}
	peer.Status.ContainerStatuses = []core.ContainerStatus{finishedPeerContainer("main", end)}
	switch timing {
	case "unknown":
		peer.Status.ContainerStatuses = nil
	case "deleting":
		peer.Status.ContainerStatuses[0].State.Terminated.FinishedAt = meta.NewTime(time.Unix(99, 0))
		peer.DeletionTimestamp = &meta.Time{Time: time.Unix(200, 0)}
	case "init":
		peer.Spec.InitContainers = []core.Container{{Name: "init"}}
		peer.Status.InitContainerStatuses = []core.ContainerStatus{finishedPeerContainer("init", end)}
		peer.Status.ContainerStatuses[0] = finishedPeerContainer("main", 99)
	case "sidecar":
		peer.Spec.Containers = append(peer.Spec.Containers, core.Container{Name: "wait"})
		peer.Status.ContainerStatuses = append(peer.Status.ContainerStatuses, finishedPeerContainer("wait", 99))
	case "condition unknown":
		pending.Status.Conditions[0].LastTransitionTime = meta.Time{}
	}

	return in
}

func TestPinnedVolumeRequiresCompletePeerTermination(t *testing.T) {
	for _, mode := range []string{"complete", "missing", "unknown", "running", "wrong name", "duplicate", "missing ephemeral", "late ephemeral"} {
		t.Run(mode, func(t *testing.T) {
			in := peerReleaseProjection(core.PodFailed, "before")
			peer := in.Pods[1]
			peer.Spec.InitContainers = []core.Container{{Name: "init"}}
			peer.Status.InitContainerStatuses = []core.ContainerStatus{finishedPeerContainer("init", 99)}
			peer.Spec.EphemeralContainers = []core.EphemeralContainer{{EphemeralContainerCommon: core.EphemeralContainerCommon{Name: "debug"}}}
			peer.Status.EphemeralContainerStatuses = []core.ContainerStatus{finishedPeerContainer("debug", 99)}
			switch mode {
			case "complete":
				assertExternalPinnedFailure(t, project(t, in))
				return
			case "missing":
				peer.Status.ContainerStatuses = nil
			case "unknown":
				peer.Status.ContainerStatuses[0].State.Terminated.FinishedAt = meta.Time{}
			case "running":
				peer.Status.ContainerStatuses[0].State = core.ContainerState{Running: &core.ContainerStateRunning{}}
			case "wrong name":
				peer.Status.ContainerStatuses[0].Name = "other"
			case "duplicate":
				peer.Status.ContainerStatuses = append(peer.Status.ContainerStatuses, finishedPeerContainer("main", 99))
			case "missing ephemeral":
				peer.Status.EphemeralContainerStatuses = nil
			case "late ephemeral":
				peer.Status.EphemeralContainerStatuses[0] = finishedPeerContainer("debug", 101)
			}
			reviewAssertWaits(t, in)
		})
	}
}

func TestPinnedVolumeAttributesShortageToVolumeNode(t *testing.T) {
	for _, tc := range []struct {
		message string
		fail    bool
	}{
		{"0/1 nodes are available: 1 Insufficient memory.", true},
		{"0/2 nodes are available: 1 Insufficient memory, 1 node(s) didn't match PersistentVolume's node affinity.", true},
		{"0/3 nodes are available: 2 node(s) had volume node affinity conflict, 1 Insufficient memory. preemption: 0/3 nodes are available: 3 Preemption is not helpful for scheduling.", true},
		{"0/2 nodes are available: 1 Insufficient memory, 1 node(s) didn't satisfy plugin(s) [NodeAffinity].", true},
		{"0/3 nodes are available: 1 Insufficient memory, 1 node(s) had volume node affinity conflict, 1 node(s) didn't satisfy plugin(s) [NodeAffinity].", true},
		{"0/2 nodes are available: 1 Insufficient memory, 1 node(s) didn't match Pod's node affinity/selector.", false},
		{"0/2 nodes are available: 1 Insufficient memory, 1 node(s) were unschedulable.", false},
		{"0/3 nodes are available: 1 Insufficient memory, 1 node(s) had volume node affinity conflict, 1 node(s) had untolerated taint.", false},
		{"0/2 nodes are available: 2 Insufficient memory.", false},
		{"0/3 nodes are available: 2 Insufficient memory, 1 node(s) had volume node affinity conflict.", false},
		{"0/2 nodes are available: 1 Insufficient memory.", false},
		{"Insufficient memory", false},
		{"0/1 nodes are available: 1 node(s) had untolerated taint. preemption: 1 Insufficient memory", false},
	} {
		t.Run(tc.message, func(t *testing.T) {
			in := busyPinnedMemory()
			in.Pods[0].Status.Conditions[0].Message = tc.message
			if tc.fail {
				assertExternalPinnedFailure(t, project(t, in))
			} else {
				reviewAssertWaits(t, in)
			}
		})
	}
}

func TestPinnedVolumeWaitsOnCordonedSingleNode(t *testing.T) {
	in := busyPinnedMemory()
	in.Nodes[0].Spec.Unschedulable = true
	in.Pods[0].Status.Conditions[0].Message = "0/1 nodes are available: 1 Insufficient memory."
	reviewAssertWaits(t, in)
}
