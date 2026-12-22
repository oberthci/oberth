package argojob

import (
	"github.com/oberthci/oberth/internal/nativebinding"
	"testing"

	"github.com/oberthci/oberth/internal/argowatch"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

type workspaceCapacityCache struct {
	Cache
	nodes []*core.Node
}

func (c workspaceCapacityCache) OnChange(func(string)) {}

func (c workspaceCapacityCache) ResourceSnapshot() argowatch.ResourceCapacity {
	return argowatch.ObserveResources(c.nodes)
}

func TestWorkspaceVolumeEvidenceReadsBoundPVAndFailsClosed(t *testing.T) {
	for _, kind := range []string{"bound", "stale binding", "missing volume", "not a volume wait"} {
		t.Run(kind, func(t *testing.T) {
			claim := &core.PersistentVolumeClaim{ObjectMeta: meta.ObjectMeta{Name: "work", Namespace: "ci", UID: "claim-uid"}, Spec: core.PersistentVolumeClaimSpec{VolumeName: "disk"}}
			pv := &core.PersistentVolume{ObjectMeta: meta.ObjectMeta{Name: "disk"}, Spec: core.PersistentVolumeSpec{ClaimRef: &core.ObjectReference{Name: "work", Namespace: "ci", UID: "claim-uid"}}}
			if kind == "stale binding" {
				pv.Spec.ClaimRef.UID = "old-uid"
			}
			kube := fake.NewClientset(claim, pv)
			if kind == "missing volume" {
				if err := kube.CoreV1().PersistentVolumes().Delete(t.Context(), "disk", meta.DeleteOptions{}); err != nil {
					t.Fatal(err)
				}
			}
			pod := &core.Pod{Spec: core.PodSpec{Volumes: []core.Volume{{Name: "work", VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: "work"}}}}}, Status: core.PodStatus{Phase: core.PodPending, Conditions: []core.PodCondition{{Type: core.PodScheduled, Status: core.ConditionFalse, Reason: "Unschedulable", Message: "PersistentVolume's node affinity conflict"}}}}
			if kind == "not a volume wait" {
				pod.Status.Conditions[0].Message = "node(s) had untolerated taint"
			}
			e := newTestExecutor(t, Config{VolumeClaims: kube.CoreV1().PersistentVolumeClaims("ci"), Volumes: kube.CoreV1().PersistentVolumes(), Cache: workspaceCapacityCache{nodes: []*core.Node{{ObjectMeta: meta.ObjectMeta{Name: "assigned"}}}}})
			in := Projection{Pods: []*core.Pod{pod, pod.DeepCopy()}}
			before := len(kube.Actions())
			e.workspaceVolumeEvidence(t.Context(), &in)
			if got := in.WorkspaceVolumes["work"]; (got != nil) != (kind == "bound") {
				t.Fatal("wrong binding evidence", got)
			}
			reads := len(kube.Actions()) - before
			want := 2
			if kind == "not a volume wait" {
				want = 0
			}
			if reads != want {
				t.Fatal("unexpected reads", reads, want)
			}
			if kind == "bound" && len(in.Nodes) != 1 {
				t.Fatal("node capacities missing")
			}
		})
	}
}

func TestWorkspacePlacementHookUsesNativeResourceSnapshot(t *testing.T) {
	cache := workspaceCapacityCache{nodes: []*core.Node{{ObjectMeta: meta.ObjectMeta{Name: "large"}}}}
	e := newTestExecutor(t, Config{Cache: cache})
	hook := e.Hooks(nativebinding.Preparation{}).PlacementNodes
	if hook == nil || len(hook()) != 1 || hook()[0].Name != "large" {
		t.Fatal("live admission lacks node evidence")
	}
}

func TestVolumeCapacityReasonKeepsLongNodeInDetail(t *testing.T) {
	if got := volumeCapacityReason("node-with-a-long-descriptive-host-name", core.ResourceMemory, "8Gi", "4Gi"); got != reasonVolumeNode {
		t.Fatal("reason exceeded row budget", got)
	}
}
