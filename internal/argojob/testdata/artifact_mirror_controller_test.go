package controller

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/argoproj/argo-workflows/v4/config"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/util/logging"
	"github.com/argoproj/argo-workflows/v4/workflow/common"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/record"
)

func TestOberthArtifactMirrors(t *testing.T) {
	t.Setenv("INFORMER_WRITE_BACK", "true")
	files, err := filepath.Glob(filepath.Join(os.Getenv("OBERTH_ARTIFACT_MIRROR_CASES"), "*.json"))
	if err != nil || len(files) != 36 {
		t.Fatal("artifact oracle cases missing", len(files), err)
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) { artifactMirrorPod(t, file) })
	}
}

func artifactMirrorPod(t *testing.T, file string) {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var test struct {
		Workflow *wf.Workflow
		Refusal  string
	}
	if err := json.Unmarshal(raw, &test); err != nil {
		t.Fatal(err)
	}
	w := test.Workflow
	w.Name, w.GenerateName, w.Namespace = "artifact-mirror", "", "default"
	sa := defaultServiceAccount.DeepCopy()
	sa.Name = w.Spec.Executor.ServiceAccountName
	ctx := logging.TestContext(t.Context())
	cancel, c := newController(ctx, w, sa, defaultServiceAccount, func(c *WorkflowController) {
		c.eventRecorderManager = &testEventRecorderManager{eventRecorder: record.NewFakeRecorder(10000)}
		c.Config.Images["example.test/build:1"] = config.Image{Cmd: []string{}}
		c.Config.Images["oberth.ci/helper:1"] = config.Image{Cmd: []string{}}
		c.Config.ArtifactDrivers = []config.ArtifactDriver{{Name: "oberth", Image: "oberth.ci/helper:1"}}
	})
	defer cancel()
	woc := newWorkflowOperationCtx(ctx, w, c)
	woc.operate(ctx)
	pods, err := c.kubeclientset.CoreV1().Pods(w.Namespace).List(ctx, meta.ListOptions{})
	if err != nil || len(pods.Items) != 1 {
		t.Fatal("expected native Pod", len(pods.Items), woc.wf.Status, err)
	}
	pod := pods.Items[0]
	i := slices.IndexFunc(pod.Spec.Containers, func(c core.Container) bool { return c.Name == "main" })
	if i < 0 {
		t.Fatal("native main missing")
	}
	main := pod.Spec.Containers[i]
	armed := slices.Contains(main.Command, "/oberth-hold/bin/oberth-hold")
	if armed != (test.Refusal == "") {
		t.Fatal("native wrapper disagrees with artifact safety", main.Command, test.Refusal)
	}
	if !armed {
		return
	}
	for _, input := range w.Spec.Templates[0].Inputs.Artifacts {
		checkPrivateArtifactMount(t, pod, main, input)
	}
	// Inputs are materialized by init; native output collection remains in wait.
	// The wrapper holds main open, so Argo cannot publish outputs during a fix.
	if !slices.ContainsFunc(pod.Spec.Containers, func(c core.Container) bool { return c.Name == "wait" }) || woc.wf.Status.Nodes[pod.Annotations[common.AnnotationKeyNodeID]].Outputs != nil {
		t.Fatal("output artifact published before main finished")
	}
	t.Log("armed with Pod-private artifact copies and no writable shared mirror")
}

func checkPrivateArtifactMount(t *testing.T, pod core.Pod, main core.Container, input wf.Artifact) {
	t.Helper()
	i := slices.IndexFunc(main.VolumeMounts, func(m core.VolumeMount) bool { return m.MountPath == input.Path })
	if i < 0 {
		t.Fatal("native artifact mount missing", input.Name)
	}
	mount := main.VolumeMounts[i]
	v := slices.IndexFunc(pod.Spec.Volumes, func(v core.Volume) bool { return v.Name == mount.Name })
	if v < 0 || pod.Spec.Volumes[v].EmptyDir == nil || input.Plugin == nil && mount.SubPath != input.Name {
		t.Fatal("held artifact is not a private materialized copy", mount, pod.Spec.Volumes)
	}
	for _, c := range append(slices.Clone(pod.Spec.Containers), pod.Spec.InitContainers...) {
		if c.Name == "mirror" {
			if !slices.Contains(c.VolumeMounts, mount) {
				t.Fatal("native mirror lost the private artifact mount", c)
			}
			// The source tree may be edited during a hold; only other inputs
			// need a mirror without writable shared storage.
			if input.Path != "/work/src" {
				checkMirrorStorage(t, pod, c)
			}
		}
	}
}

func checkMirrorStorage(t *testing.T, pod core.Pod, c core.Container) {
	t.Helper()
	for _, m := range c.VolumeMounts {
		v := slices.IndexFunc(pod.Spec.Volumes, func(v core.Volume) bool { return v.Name == m.Name })
		if v < 0 {
			t.Fatal("mirror volume missing", m)
		}
		volume := pod.Spec.Volumes[v]
		if !m.ReadOnly && volume.EmptyDir == nil && (volume.PersistentVolumeClaim == nil || !volume.PersistentVolumeClaim.ReadOnly) {
			t.Fatal("armed mirror exposes writable shared storage", m, volume)
		}
	}
}
