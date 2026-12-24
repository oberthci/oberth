package argojob_test

import (
	"testing"

	core "k8s.io/api/core/v1"
)

// N1: Oberth's own placement patch pins Pods by MatchFields metadata.name.
// kube-scheduler's NodeAffinity PreFilter then narrows the node set and
// reports every excluded node as "node(s) didn't satisfy plugin(s) [NodeAffinity]"
// (k8s v1.35.7 schedule_one.go:542, nodeaffinity PreFilter). The Insufficient
// count still belongs to the volume node: the issue's case must fail at once.
func TestReview3PlacementPinnedNodesStillFail(t *testing.T) {
	for _, msg := range []string{
		"0/2 nodes are available: 1 Insufficient memory, 1 node(s) didn't satisfy plugin(s) [NodeAffinity]. preemption: 0/2 nodes are available: 2 Preemption is not helpful for scheduling.",
		"0/3 nodes are available: 1 Insufficient memory, 1 node(s) didn't match PersistentVolume's node affinity, 1 node(s) didn't satisfy plugin(s) [NodeAffinity].",
	} {
		t.Run(msg, func(t *testing.T) {
			in := busyPinnedMemory()
			in.Pods[0].Status.Conditions[0].Message = msg
			out := project(t, in)
			if out.Status != "failed" {
				t.Logf("never-fit step still waits: status=%s step=%s reason=%q", out.Status, out.Steps[0].Status, out.Steps[0].DisplayReason)
			}
			assertExternalPinnedFailure(t, out)
		})
	}
}

// N2: kube-scheduler assumes peer A, binds it asynchronously
// (schedule_one.go:117-133), and fails B against the assumed A. B's
// Unschedulable status can reach the watch before A's binding: A is then a
// live same-run Pod, Pending, unassigned, not reported Unschedulable.
func TestReview3InFlightPeerBinding(t *testing.T) {
	in := busyPinnedMemory()
	peer := in.Pods[0].DeepCopy()
	peer.Name, peer.UID, peer.Annotations = "peer", "peer-uid", nil
	peer.Spec.NodeName, peer.Status.Phase, peer.Status.Conditions = "", core.PodPending, nil
	in.Pods = append(in.Pods, peer)
	reviewAssertWaits(t, in)
}
