package argoworkflow

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"

	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestHoldSharedStorageVolumeResolution(t *testing.T) {
	for _, shape := range []string{"workflow PVC", "template PVC", "claim alias", "unmounted", "read-only mount", "read-only claim", "per-run", "template shadows PVC", "PVC shadows per-run"} {
		t.Run(shape, func(t *testing.T) {
			w := sharedStorageVolumeWorkflow(shape)
			refused := shape == "workflow PVC" || shape == "template PVC" || shape == "claim alias" || shape == "PVC shadows per-run"
			entry := holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0]
			if entry.HoldEligible == refused || refused && entry.HoldRefusal != "shared storage" {
				t.Fatal("wrong shared storage resolution", entry)
			}
		})
	}
}

func TestHoldSharedStorageDevices(t *testing.T) {
	for _, actor := range []string{"main", "sidecar", "restartable init", "ordinary init"} {
		t.Run(actor, func(t *testing.T) {
			w := sharedStorageVolumeWorkflow("per-run")
			leaf := &w.Spec.Templates[0]
			device := core.Container{VolumeDevices: []core.VolumeDevice{{Name: "cache", DevicePath: "/dev/cache"}}}
			switch actor {
			case "main":
				leaf.Container.VolumeDevices = device.VolumeDevices
			case "sidecar":
				leaf.Sidecars = []wf.UserContainer{{Container: device}}
			default:
				if actor == "restartable init" {
					device.RestartPolicy = new(core.ContainerRestartPolicyAlways)
				}
				leaf.InitContainers = []wf.UserContainer{{Container: device}}
			}
			entry := holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0]
			refused := actor != "ordinary init"
			if entry.HoldEligible == refused || refused && entry.HoldRefusal != "shared storage" {
				t.Fatal("wrong active device decision", entry)
			}
		})
	}
}

func sharedStorageVolumeWorkflow(shape string) *wf.Workflow {
	w := sourceWorkflow()
	leaf := &w.Spec.Templates[0]
	v := core.Volume{Name: "cache", VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: "shared"}}}
	w.Spec.Volumes = []core.Volume{v}
	leaf.Container.VolumeMounts = []core.VolumeMount{{Name: "cache", MountPath: "/cache", ReadOnly: shape == "read-only mount"}}
	switch shape {
	case "template PVC":
		w.Spec.Volumes, leaf.Volumes = nil, []core.Volume{v}
	case "claim alias":
		w.Spec.VolumeClaimTemplates = []core.PersistentVolumeClaim{{ObjectMeta: meta.ObjectMeta{Name: "shared"}}}
	case "unmounted":
		leaf.Container.VolumeMounts = nil
	case "read-only claim":
		w.Spec.Volumes[0].PersistentVolumeClaim.ReadOnly = true
	case "per-run":
		w.Spec.Volumes = nil
		w.Spec.VolumeClaimTemplates = []core.PersistentVolumeClaim{{ObjectMeta: meta.ObjectMeta{Name: "cache"}}}
	case "template shadows PVC":
		leaf.Volumes = []core.Volume{{Name: "cache", VolumeSource: core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{}}}}
	case "PVC shadows per-run":
		w.Spec.VolumeClaimTemplates = []core.PersistentVolumeClaim{{ObjectMeta: meta.ObjectMeta{Name: "cache"}}}
	}

	return w
}
