package argoworkflow

import (
	"github.com/oberthci/oberth/internal/admissioncontract"
	"slices"
	"strconv"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestHoldSourceWithoutMirror(t *testing.T) {
	for _, tc := range []struct{ shape, refusal string }{
		{"SYS_ADMIN", ""}, {"workspace emptyDir", ""}, {"node_modules emptyDir", ""},
		{"workspace PVC", "source overlaps a volume"}, {"per-run claim", ""},
	} {
		shape := tc.shape
		t.Run(shape, func(t *testing.T) {
			w := sourceWorkflow()
			main := w.Spec.Templates[0].Container
			if shape == "SYS_ADMIN" {
				main.SecurityContext = &core.SecurityContext{Capabilities: &core.Capabilities{Add: []core.Capability{"SYS_ADMIN"}}}
			} else {
				mount := core.VolumeMount{Name: "work", MountPath: "/work"}
				volume := core.Volume{Name: "work", VolumeSource: core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{}}}
				switch shape {
				case "node_modules emptyDir":
					mount.MountPath = "/work/src/node_modules"
				case "workspace PVC":
					volume.VolumeSource = core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: "workspace"}}
				case "per-run claim":
					w.Spec.VolumeClaimTemplates = []core.PersistentVolumeClaim{{ObjectMeta: meta.ObjectMeta{Name: "work"}}}
				}
				if shape != "per-run claim" {
					w.Spec.Volumes = []core.Volume{volume}
				}
				main.VolumeMounts = []core.VolumeMount{mount}
			}
			entry := holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0]
			if entry.HoldEligible != (tc.refusal == "") || string(entry.HoldRefusal) != tc.refusal {
				t.Fatal("source-only eligibility changed without a mirror", entry)
			}
		})
	}
}

func TestHoldSourceWithMirror(t *testing.T) {
	for _, init := range []bool{false, true} {
		for _, storage := range []string{"writable PVC", "template PVC", "PVC at /work", "claim template", "volume device", "sidecar writer"} {
			t.Run(storage+"/mirror/init="+strconv.FormatBool(init), func(t *testing.T) {
				w := sourceMirrorWorkflow(init, storage)
				entry := holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0]
				unsafe := storage != "claim template"
				reason := ""
				if unsafe {
					reason = "shared storage"
				}
				if storage == "PVC at /work" {
					reason = "source overlaps a volume"
				}
				if storage == "volume device" {
					reason = "uses a volume device"
				}
				checkInspectionMode(t, entry, reason)
			})
		}
	}
}

func sourceMirrorWorkflow(init bool, storage string) *wf.Workflow {
	base := storage
	if slices.Contains([]string{"template PVC", "PVC at /work", "volume device"}, storage) {
		base = "writable PVC"
	}
	w := privateMirrorWorkflow(true, init, base)
	leaf := &w.Spec.Templates[0]
	switch storage {
	case "template PVC":
		leaf.Volumes, w.Spec.Volumes = w.Spec.Volumes, nil
	case "PVC at /work":
		leaf.Container.VolumeMounts[0].MountPath = "/work"
	case "volume device":
		leaf.Container.VolumeMounts = nil
		leaf.Container.VolumeDevices = []core.VolumeDevice{{Name: "cache", DevicePath: "/dev/cache"}}
	}
	return w
}

func TestHoldSharedStorageReason(t *testing.T) {
	for _, name := range []string{"cli", "wire", strings.Repeat("a", 20), strings.Repeat("b", 100)} {
		t.Run(name, func(t *testing.T) {
			w := privateMirrorWorkflow(false, false, "writable PVC")
			w.Spec.Templates[0].Inputs.Artifacts[1].Name = name
			entry := holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0]
			if !entry.HoldEligible || entry.HoldPatchOnly != "shared storage" || entry.HoldRefusal != "" {
				t.Fatal("template-wide refusal depends on input name", entry)
			}
		})
	}
}

func TestHoldPrivateArtifactMirrors(t *testing.T) {
	for _, sourceOnly := range []bool{false, true} {
		for _, init := range []bool{false, true} {
			for _, storage := range []string{"private", "emptyDir", "read-only PVC", "read-only claim", "writable PVC", "claim template", "sidecar writer"} {
				t.Run(storage+"/sourceOnly="+strconv.FormatBool(sourceOnly)+"/init="+strconv.FormatBool(init), func(t *testing.T) {
					w := privateMirrorWorkflow(sourceOnly, init, storage)
					entry := holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0]
					reason := ""
					if storage == "writable PVC" || storage == "sidecar writer" {
						reason = "shared storage"
					}
					checkInspectionMode(t, entry, reason)

				})
			}
		}
	}
}

func privateMirrorWorkflow(sourceOnly, init bool, storage string) *wf.Workflow {
	w := sourceWorkflow()
	leaf := &w.Spec.Templates[0]
	if !sourceOnly {
		leaf.Inputs.Artifacts = append(leaf.Inputs.Artifacts, wf.Artifact{Name: "data", Path: "/inputs/data", ArtifactLocation: wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: "input"}}})
	}
	mirror := wf.UserContainer{MirrorVolumeMounts: new(true), Container: core.Container{Name: "mirror", Image: "example.test/image:1"}}
	if storage != "private" {
		v := core.Volume{Name: "cache", VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: "cache"}}}
		if storage == "emptyDir" {
			v.VolumeSource = core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{}}
		}
		if storage == "claim template" {
			w.Spec.VolumeClaimTemplates = []core.PersistentVolumeClaim{{ObjectMeta: meta.ObjectMeta{Name: v.Name}}}
		} else {
			if storage == "read-only claim" {
				v.PersistentVolumeClaim.ReadOnly = true
			}
			w.Spec.Volumes = []core.Volume{v}
		}
		leaf.Container.VolumeMounts = []core.VolumeMount{{Name: "cache", MountPath: "/cache", ReadOnly: storage == "read-only PVC" || storage == "sidecar writer"}}
		if storage == "sidecar writer" {
			mirror.VolumeMounts = []core.VolumeMount{{Name: "cache", MountPath: "/writer"}}
		}
	}
	if init {
		mirror.RestartPolicy = new(core.ContainerRestartPolicyAlways)
		leaf.InitContainers = []wf.UserContainer{mirror}
	} else {
		leaf.Sidecars = []wf.UserContainer{mirror}
	}
	return w
}

func checkInspectionMode(t *testing.T, entry admissioncontract.PlanEntry, reason string) {
	t.Helper()
	if string(inspectionRefusal(entry)) != reason || entry.HoldEligible != (reason == "" || reason == "shared storage") {
		t.Fatal("wrong inspection mode", entry)
	}
}
