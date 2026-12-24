package argojob_test

import (
	"testing"

	core "k8s.io/api/core/v1"
)

func TestPinnedVolumeWaitsForUnassignedRunPod(t *testing.T) {
	for _, scope := range []string{"same run", "other run"} {
		for _, state := range []string{"binding", "scheduled", "unschedulable", "finished", "foreign namespace", "foreign owner"} {
			t.Run(state+"/"+scope, func(t *testing.T) {
				in := pinnedOccupantProjection("unassigned")
				peer := in.Pods[1]
				if scope == "other run" {
					peer.Labels["workflows.argoproj.io/workflow"] = "another-run"
					peer.OwnerReferences[0].Name, peer.OwnerReferences[0].UID = "another-run", "another-uid"
					in.Pods, in.VolumeNodePods = in.Pods[:1], []*core.Pod{peer}
				}
				peer.Status.Phase, peer.Status.Conditions = core.PodPending, nil
				switch state {
				case "scheduled":
					peer.Status.Conditions = []core.PodCondition{{Type: core.PodScheduled, Status: core.ConditionTrue}}
				case "unschedulable":
					peer.Status.Conditions = in.Pods[0].Status.Conditions
				case "finished":
					peer.Status.Phase = core.PodSucceeded
				case "foreign namespace":
					peer.Namespace = "elsewhere"
				case "foreign owner":
					peer.OwnerReferences = nil
				}
				if state == "binding" || state == "scheduled" {
					reviewAssertWaits(t, in)
				} else {
					assertExternalPinnedFailure(t, project(t, in))
				}
			})
		}
	}
}
