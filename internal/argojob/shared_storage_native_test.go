package argojob_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestHoldSharedStorageNative(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, actor string
		storage     []string
	}{
		{"main", "main", []string{"writable", "read-only mount"}},
		{"sidecar", "sidecar", []string{"writable", "read-only mount", "device", "per-run device"}},
		{"restartable init", "restartable init", []string{"writable", "read-only mount", "device", "per-run device"}},
		{"device", "main", []string{"device", "per-run device"}},
		// Each safe variant is paired with the writable claim it remedies.
		// The pair must discriminate even when the safe case already armed.
		{"read-only", "sidecar", []string{"writable", "read-only mount", "read-only claim"}},
		{"per-run", "main", []string{"writable", "per-run", "per-run mirror"}},
		{"ordinary init", "ordinary init", []string{"writable", "device", "per-run device"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			directory := t.TempDir()
			writeSharedStorageCases(t, directory, tc.actor, tc.storage)
			command := holdControllerFixture.Command(t.Context(), t, "-test.count=1", "-test.timeout=120s", "-test.run=^TestOberthSharedStorage$", "-test.v")
			command.Env = append(command.Env, "OBERTH_SHARED_STORAGE_CASES="+directory)
			raw, err := controllertest.Output(command)
			if err != nil {
				t.Fatalf("native shared storage: %v\n%s", err, raw)
			}
			t.Log(string(raw))
		})
	}
}

func sharedStorageWorkflow(kind, actor, storage string) *wf.Workflow {
	w := fixtureWorkflow(kind)
	leaf := &w.Spec.Templates[0]
	leaf.Inputs = fixtureWorkflow("definition-probe").Spec.Templates[0].Inputs
	w.Spec.Volumes = []core.Volume{{Name: "cache", VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: "build-cache", ReadOnly: storage == "read-only claim"}}}}
	if storage == "per-run" || storage == "per-run mirror" || storage == "per-run device" {
		w.Spec.Volumes = nil
		w.Spec.VolumeClaimTemplates = []core.PersistentVolumeClaim{{ObjectMeta: meta.ObjectMeta{Name: "cache"}, Spec: core.PersistentVolumeClaimSpec{AccessModes: []core.PersistentVolumeAccessMode{core.ReadWriteOnce}, Resources: core.VolumeResourceRequirements{Requests: core.ResourceList{core.ResourceStorage: resource.MustParse("1Gi")}}}}}
		if storage == "per-run device" {
			w.Spec.VolumeClaimTemplates[0].Spec.VolumeMode = new(core.PersistentVolumeBlock)
		}
	}
	writer := sharedStorageWriter(leaf, actor, storage == "per-run mirror")
	if storage == "device" || storage == "per-run device" {
		writer.VolumeDevices = []core.VolumeDevice{{Name: "cache", DevicePath: "/dev/cache"}}
	} else {
		writer.VolumeMounts = []core.VolumeMount{{Name: "cache", MountPath: "/cache", ReadOnly: storage == "read-only mount"}}
	}
	return w
}

func writeSharedStorageCase(t *testing.T, file string, w *wf.Workflow, refusal string) {
	t.Helper()
	document, err := json.Marshal(w)
	compositionOK(t, err)
	r := armingRequest(t, document)
	view := prepareArmingRequest(t, r, argoworkflow.Policy{PVCClaims: map[string]bool{"build-cache": true}}).View()
	entry := view.Plan.Entries[0]
	if entry.HoldArmed != (refusal == "") || entry.HoldEligible != (refusal == "") || string(entry.HoldRefusal) != refusal {
		t.Errorf("%s: %+v, want refusal %q", filepath.Base(file), entry, refusal)
	}
	raw, err := json.Marshal(struct {
		Workflow *wf.Workflow
		Refusal  string
	}{view.Workflow, refusal})
	compositionOK(t, err)
	compositionOK(t, os.WriteFile(file, raw, 0600))
}

func writeSharedStorageCases(t *testing.T, directory, actor string, storages []string) {
	t.Helper()
	for _, kind := range []string{"container", "script"} {
		for _, inputs := range []string{"source", "none"} {
			for _, storage := range storages {
				w := sharedStorageWorkflow(kind, actor, storage)
				if inputs == "none" {
					w.Spec.Templates[0].Inputs = wf.Inputs{}
				}
				refusal := ""
				if actor != "ordinary init" && (storage == "device" || storage == "per-run device") {
					refusal = "uses a volume device"
				}
				writeSharedStorageCase(t, filepath.Join(directory, kind+"-"+inputs+"-"+storage+".json"), w, refusal)
			}
		}
	}
}

func sharedStorageWriter(leaf *wf.Template, actor string, mirror bool) *core.Container {
	main := leaf.Container
	if leaf.Script != nil {
		main = &leaf.Script.Container
	}
	writer := main
	if actor != "main" || mirror {
		other := wf.UserContainer{Container: core.Container{Name: "writer", Image: "example.test/build:1", Command: []string{"true"}}}
		if actor == "restartable init" || actor == "ordinary init" {
			if actor == "restartable init" {
				other.RestartPolicy = new(core.ContainerRestartPolicyAlways)
			}
			leaf.InitContainers = []wf.UserContainer{other}
			writer = &leaf.InitContainers[0].Container
		} else {
			other.MirrorVolumeMounts = new(mirror)
			leaf.Sidecars = []wf.UserContainer{other}
			writer = &leaf.Sidecars[0].Container
		}
		if mirror {
			leaf.Sidecars[0].Name = "mirror"
			writer = main
		}
	}

	return writer
}
