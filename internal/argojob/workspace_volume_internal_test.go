package argojob

import (
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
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
	const wait = "PersistentVolume's node affinity conflict"
	cases := []struct {
		name, pvUID, owner, message, nodeName string
		missing, want                         bool
		reads                                 int
	}{
		{"bound", "claim-uid", "workflow-uid", wait, "", false, true, 2},
		{"stale binding", "old-uid", "workflow-uid", wait, "", false, false, 2},
		{"missing volume", "claim-uid", "workflow-uid", wait, "", true, false, 2},
		{"taint-only wait", "claim-uid", "workflow-uid", "node(s) had untolerated taint", "", false, true, 2},
		{"foreign pod", "claim-uid", "other-workflow", wait, "", false, false, 0},
		{"assigned pod", "claim-uid", "workflow-uid", wait, "assigned", false, false, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			claim := &core.PersistentVolumeClaim{ObjectMeta: meta.ObjectMeta{Name: "work", Namespace: "ci", UID: "claim-uid"}, Spec: core.PersistentVolumeClaimSpec{VolumeName: "disk"}}
			pv := &core.PersistentVolume{ObjectMeta: meta.ObjectMeta{Name: "disk"}, Spec: core.PersistentVolumeSpec{ClaimRef: &core.ObjectReference{Name: "work", Namespace: "ci", UID: types.UID(tc.pvUID)}}}
			kube := fake.NewClientset(claim, pv)
			if tc.missing {
				if err := kube.CoreV1().PersistentVolumes().Delete(t.Context(), "disk", meta.DeleteOptions{}); err != nil {
					t.Fatal(err)
				}
			}
			pod := &core.Pod{ObjectMeta: meta.ObjectMeta{OwnerReferences: []meta.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow", Name: "run", UID: types.UID(tc.owner), Controller: new(true)}}}, Spec: core.PodSpec{Volumes: []core.Volume{{Name: "work", VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: "work"}}}}}, Status: core.PodStatus{Phase: core.PodPending, Conditions: []core.PodCondition{{Type: core.PodScheduled, Status: core.ConditionFalse, Reason: "Unschedulable", Message: tc.message}}}}
			pod.Spec.NodeName = tc.nodeName
			e := newTestExecutor(t, Config{VolumeClaims: kube.CoreV1().PersistentVolumeClaims("ci"), Volumes: kube.CoreV1().PersistentVolumes(), Cache: workspaceCapacityCache{nodes: []*core.Node{{ObjectMeta: meta.ObjectMeta{Name: "assigned"}}}}})
			in := Projection{Workflow: &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "run", UID: "workflow-uid"}}, Pods: []*core.Pod{pod, pod.DeepCopy()}}
			before := len(kube.Actions())
			e.workspaceVolumeEvidence(t.Context(), &in)
			if got := in.WorkspaceVolumes["work"]; (got != nil) != tc.want {
				t.Fatal("wrong binding evidence", got)
			}
			if reads := len(kube.Actions()) - before; reads != tc.reads {
				t.Fatal("unexpected reads", reads, tc.reads)
			}
			if tc.want && len(in.Nodes) != 1 {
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
	const node = "node-with-a-long-descriptive-host-name"
	got, detail := stepmodel.VolumeWait(&stepmodel.NativeDiagnostic{Cause: "node", Source: "pod", VolumeCapacity: []stepmodel.VolumeCapacity{{Node: node, Resource: "memory", Request: "8Gi", Allocatable: "4Gi"}}})
	if got != "volume node memory too small" || !strings.Contains(detail, node) {
		t.Fatal(got, detail)
	}
}
