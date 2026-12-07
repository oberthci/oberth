package argoworkflow

import (
	"strconv"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestHoldPrivateArtifactMirrors(t *testing.T) {
	for _, sourceOnly := range []bool{false, true} {
		for _, init := range []bool{false, true} {
			for _, storage := range []string{"private", "emptyDir", "read-only PVC", "read-only claim", "writable PVC", "claim template", "sidecar writer"} {
				t.Run(storage+"/sourceOnly="+strconv.FormatBool(sourceOnly)+"/init="+strconv.FormatBool(init), func(t *testing.T) {
					w := privateMirrorWorkflow(sourceOnly, init, storage)
					entry := holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0]
					unsafe := storage == "writable PVC" || storage == "claim template" || storage == "sidecar writer"
					if entry.HoldEligible == unsafe || unsafe && entry.HoldRefusal != "input source: shared mirror" && entry.HoldRefusal != "input data: shared mirror" {
						t.Fatal("mirror isolation decision", entry)
					}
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
