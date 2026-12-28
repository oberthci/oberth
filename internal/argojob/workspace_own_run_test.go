package argojob_test

import (
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func busyPinnedMemory() argojob.Projection {
	in := pinnedWorkspace()
	in.Pods[0].Status.Conditions[0].LastTransitionTime = meta.NewTime(time.Unix(100, 0))
	in.Nodes[0].Status.Allocatable = core.ResourceList{core.ResourceMemory: resource.MustParse("9606Mi")}
	in.Pods[0].Spec.Containers[0].Resources.Requests = core.ResourceList{core.ResourceMemory: resource.MustParse("9280Mi")}
	in.Pods[0].Status.Conditions[0].Message = "0/2 nodes are available: 1 Insufficient memory, 1 node(s) did not match PersistentVolume node affinity"
	return in
}

func TestPinnedVolumeFailsWithoutOwnRunOccupant(t *testing.T) {
	for _, occupant := range []string{"none", "same run", "pending assigned", "finished", "failed", "other node", "foreign owner", "foreign namespace", "unassigned"} {
		t.Run(occupant, func(t *testing.T) {
			in := pinnedOccupantProjection(occupant)
			out := project(t, in)
			wait := occupant == "same run" || occupant == "pending assigned"
			if wait {
				if out.Status == stepmodel.RunFailed || out.Steps[0].Status != stepmodel.StepQueued || out.Failure != nil || out.Steps[0].Diagnostic.ResourceWait == nil {
					t.Fatalf("own run occupancy refused: %+v", out)
				}
			} else {
				assertExternalPinnedFailure(t, out)
			}
		})
	}
}

func pinnedOccupantProjection(occupant string) argojob.Projection {
	in := busyPinnedMemory()
	if occupant != "none" {
		peer := in.Pods[0].DeepCopy()
		peer.Name, peer.UID = "peer", "peer-uid"
		peer.Annotations = nil
		peer.Spec.NodeName, peer.Status.Phase = "small", core.PodRunning
		switch occupant {
		case "pending assigned":
			peer.Status.Phase = core.PodPending
		case "finished", "failed":
			peer.Status.Phase = core.PodSucceeded
			if occupant == "failed" {
				peer.Status.Phase = core.PodFailed
			}
			peer.Spec.Containers = []core.Container{{Name: "main"}}
			peer.Status.ContainerStatuses = []core.ContainerStatus{finishedPeerContainer("main", 99)}
		case "other node":
			peer.Spec.NodeName = "large"
		case "foreign owner":
			peer.OwnerReferences[0].UID = "foreign"
		case "foreign namespace":
			peer.Namespace = "elsewhere"
		case "unassigned":
			peer.Spec.NodeName = ""
		}
		in.Pods = append(in.Pods, peer)
	}
	return in
}

func assertExternalPinnedFailure(t *testing.T, out argojob.Observation) {
	t.Helper()
	if out.Status != stepmodel.RunFailed || out.Steps[0].Status != stepmodel.StepFailed || out.Failure == nil || out.Failure.Retry.Action != stepmodel.RetryNone {
		t.Fatalf("external occupancy kept waiting: %+v", out)
	}
	for _, want := range []string{"small", "memory request 9280Mi", "allocatable 9606Mi", "other workloads hold the rest"} {
		if !strings.Contains(out.Steps[0].Detail, want) {
			t.Fatal(want, out.Steps[0])
		}
	}
}

func TestPinnedVolumePostFilterEvidence(t *testing.T) {
	recorded := recordedUnschedulablePod(t)
	_, tail, ok := strings.Cut(recorded.Status.Conditions[0].Message, ". ")
	if !ok {
		t.Fatal("missing post-filter evidence")
	}
	in := busyPinnedMemory()
	reason := &in.Pods[0].Status.Conditions[0].Message
	*reason += ". " + tail
	assertExternalPinnedFailure(t, project(t, in))
	*reason = strings.Replace(*reason, ". no new claims", ", 1 node(s) had untolerated taint. no new claims", 1)
	reviewAssertWaits(t, in)
}

func TestPinnedVolumeWaitsForSchedulerNomination(t *testing.T) {
	in := busyPinnedMemory()
	pod := in.Pods[0]
	pod.Spec.PreemptionPolicy = new(core.PreemptLowerPriority)
	pod.Status.NominatedNodeName = in.Nodes[0].Name
	reviewAssertWaits(t, in)
	pod.Status.NominatedNodeName = ""
	assertExternalPinnedFailure(t, project(t, in))
}

func TestPinnedVolumeNeedsSchedulerAndSingleNodeEvidence(t *testing.T) {
	for _, evidence := range []string{"no insufficiency", "multiple volume nodes", "missing allocatable", "unknown requested resource"} {
		t.Run(evidence, func(t *testing.T) {
			in := busyPinnedMemory()
			switch evidence {
			case "no insufficiency":
				in.Pods[0].Status.Conditions[0].Message = "node(s) had untolerated taint"
			case "multiple volume nodes":
				in.WorkspaceVolumes["workspace"].Spec.NodeAffinity.Required.NodeSelectorTerms[0].MatchFields[0].Values = []string{"small", "large"}
			case "missing allocatable":
				in.Nodes[0].Status.Allocatable = nil
			case "unknown requested resource":
				in.Pods[0].Status.Conditions[0].Message = "Insufficient cpu"
			}
			if out := project(t, in); out.Status == stepmodel.RunFailed {
				t.Fatal("insufficient evidence refused", out)
			}
		})
	}
}

func TestPinnedVolumeLongNodeKeepsResource(t *testing.T) {
	in := busyPinnedMemory()
	name := "node-with-a-long-descriptive-host-name"
	in.Nodes[0].Name = name
	in.WorkspaceVolumes["workspace"].Spec.NodeAffinity.Required.NodeSelectorTerms[0].MatchFields[0].Values = []string{name}
	peer := in.Pods[0].DeepCopy()
	peer.Name, peer.UID, peer.Spec.NodeName, peer.Status.Phase = "peer", "peer-uid", name, core.PodRunning
	peer.Annotations = nil
	in.Pods = append(in.Pods, peer)
	got := project(t, in).Steps[0]
	if got.DisplayReason != "volume node memory busy" || len(got.DisplayReason) > 40 || !stepmodel.NativeWait(got.DisplayReason) || !strings.Contains(got.Detail, name) {
		t.Fatal(got)
	}
}
