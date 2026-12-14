package argojob_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestArtifactMirrorNative(t *testing.T) {
	t.Parallel()
	// Cases stay serial: they write one batch consumed by the native controller below.
	directory := t.TempDir()
	for _, kind := range []string{"container", "script"} {
		for _, shape := range []string{"artifacts", "private mirror", "private init mirror", "readonly mirror", "readonly claim mirror", "shared mirror", "shared init mirror", "source mirror", "source shared mirror", "source mixed shared mirror", "source mixed readonly mirror", "claim mirror", "sidecar writer", "optional", "volume", "remount", "unknown", "secret", "output secret", "archive secret"} {
			w, refusal := artifactMirrorWorkflow(kind, shape)
			document, err := json.Marshal(w)
			compositionOK(t, err)
			r := armingRequest(t, document)
			r.Grants = []admissioncontract.GrantEvidence{{Repository: r.Repository, File: r.SelectedFile, Step: "build", Kind: "cluster-secret", Path: "private", Revision: "approved", State: admissioncontract.StateVerified}}
			view := prepareArmingRequest(t, r, argoworkflow.Policy{PVCClaims: map[string]bool{"build-cache": true}}).View()
			entry := view.Plan.Entries[0]
			patchOnly := refusal == "reads a secret" || refusal == "shared storage"
			if patchOnly {
				if string(entry.HoldPatchOnly) != refusal {
					t.Errorf("restricted mode missing: %+v", entry)
				}
				refusal = ""
			}
			if entry.HoldArmed != (refusal == "") || entry.HoldEligible != (refusal == "") || string(entry.HoldRefusal) != refusal || len(entry.UnarmedReason()) > 40 {
				// Write the oracle input even if admission is wrong, so native
				// assertions independently decide whether the Pod was wrapped.
				t.Errorf("%s/%s: %+v, want refusal %q", kind, shape, entry, refusal)
			}
			raw, err := json.Marshal(struct {
				Workflow *wf.Workflow
				Refusal  string
			}{view.Workflow, refusal})
			compositionOK(t, err)
			compositionOK(t, os.WriteFile(filepath.Join(directory, kind+"-"+shape+".json"), raw, 0600))
		}
	}
	command := holdControllerFixture.Command(t.Context(), t, "-test.count=1", "-test.timeout=120s", "-test.run=^TestOberthArtifactMirrors$", "-test.v")
	command.Env = append(command.Env, "OBERTH_ARTIFACT_MIRROR_CASES="+directory)
	raw, err := controllertest.Output(command)
	if err != nil {
		t.Fatalf("native artifact isolation: %v\n%s", err, raw)
	}
	t.Log(string(raw))
}

func artifactMirrorWorkflow(kind, shape string) (*wf.Workflow, string) {
	w := fixtureWorkflow(kind)
	leaf := &w.Spec.Templates[0]
	leaf.Inputs.Artifacts = []wf.Artifact{
		{Name: "cli", Path: "/inputs/cli", ArtifactLocation: wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: "cli"}}},
		{Name: "wire", Path: "/inputs/wire", ArtifactLocation: wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: "wire"}}},
	}
	leaf.Outputs.Artifacts = []wf.Artifact{{Name: "result", Path: "/tmp/result", ArtifactLocation: wf.ArtifactLocation{S3: &wf.S3Artifact{S3Bucket: wf.S3Bucket{Bucket: "results"}, Key: "result"}}}}
	if strings.HasPrefix(shape, "source ") {
		inputs := leaf.Inputs.Artifacts
		leaf.Inputs = fixtureWorkflow("definition-probe").Spec.Templates[0].Inputs
		if strings.HasPrefix(shape, "source mixed ") {
			leaf.Inputs.Artifacts = append(leaf.Inputs.Artifacts, inputs...)
		}
	}
	main := leaf.Container
	if leaf.Script != nil {
		main = &leaf.Script.Container
	}
	mirror := wf.UserContainer{MirrorVolumeMounts: new(true), Container: core.Container{Name: "mirror", Image: "example.test/build:1", Command: []string{"true"}}}
	refusal := ""
	switch shape {
	case "artifacts":
		return w, refusal
	case "readonly mirror", "readonly claim mirror", "shared mirror", "shared init mirror", "source shared mirror", "source mixed shared mirror", "source mixed readonly mirror", "claim mirror", "sidecar writer":
		refusal = artifactMirrorStorage(w, main, &mirror, shape)
	case "optional":
		leaf.Inputs.Artifacts[1].Optional = true
		refusal = "input wire: optional mount"
	case "volume":
		leaf.Volumes = []core.Volume{{Name: "work", VolumeSource: core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{}}}}
		main.VolumeMounts = []core.VolumeMount{{Name: "work", MountPath: "/inputs"}}
		refusal = "input cli: mutable volume"
	case "remount":
		mirror.SecurityContext = &core.SecurityContext{Capabilities: &core.Capabilities{Add: []core.Capability{"SYS_ADMIN"}}}
		refusal = "input cli: can remount"
	case "unknown":
		leaf.Inputs.Artifacts[1].ArtifactLocation = wf.ArtifactLocation{HTTP: &wf.HTTPArtifact{URL: "https://example.test/unproven"}}
		refusal = "input wire: origin unknown"
	case "secret", "output secret", "archive secret":
		artifactMirrorSecret(leaf, &mirror, shape)
		refusal = "reads a secret"
	}
	if slices.Contains([]string{"private init mirror", "shared init mirror"}, shape) {
		mirror.RestartPolicy = new(core.ContainerRestartPolicyAlways)
		leaf.InitContainers = []wf.UserContainer{mirror}
	} else {
		leaf.Sidecars = []wf.UserContainer{mirror}
	}
	return w, refusal
}

func artifactMirrorStorage(w *wf.Workflow, main *core.Container, mirror *wf.UserContainer, shape string) string {
	w.Spec.Volumes = []core.Volume{{Name: "cache", VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: "build-cache", ReadOnly: shape == "readonly claim mirror"}}}}
	main.VolumeMounts = []core.VolumeMount{{Name: "cache", MountPath: "/cache", ReadOnly: shape == "readonly mirror" || shape == "source mixed readonly mirror" || shape == "sidecar writer"}}
	if shape == "claim mirror" {
		w.Spec.Volumes = nil
		w.Spec.VolumeClaimTemplates = []core.PersistentVolumeClaim{{ObjectMeta: meta.ObjectMeta{Name: "cache"}, Spec: core.PersistentVolumeClaimSpec{AccessModes: []core.PersistentVolumeAccessMode{core.ReadWriteOnce}, Resources: core.VolumeResourceRequirements{Requests: core.ResourceList{core.ResourceStorage: resource.MustParse("1Gi")}}}}}
	}
	if shape == "sidecar writer" {
		mirror.VolumeMounts = []core.VolumeMount{{Name: "cache", MountPath: "/writer"}}
	}
	if shape == "readonly mirror" || shape == "source mixed readonly mirror" || shape == "readonly claim mirror" || shape == "claim mirror" {
		return ""
	}
	return "shared storage"
}

func artifactMirrorSecret(leaf *wf.Template, mirror *wf.UserContainer, shape string) {
	selector := &core.SecretKeySelector{LocalObjectReference: core.LocalObjectReference{Name: "private"}, Key: "key"}
	location := wf.ArtifactLocation{S3: &wf.S3Artifact{S3Bucket: wf.S3Bucket{Bucket: "results", AccessKeySecret: selector}, Key: "result"}}
	switch shape {
	case "secret":
		mirror.Env = []core.EnvVar{{Name: "PRIVATE", ValueFrom: &core.EnvVarSource{SecretKeyRef: selector}}}
	case "output secret":
		leaf.Outputs.Artifacts[0].ArtifactLocation = location
	case "archive secret":
		leaf.ArchiveLocation = &location
	}
}
