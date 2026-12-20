package argoworkflow

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/pkg/argoworkflow/defaults"
	core "k8s.io/api/core/v1"
)

func TestBuildLintUsesRunCacheAndPodScratch(t *testing.T) {
	document, err := os.ReadFile("../../.oberth/build.yaml")
	if err != nil {
		t.Fatal(err)
	}
	wf, err := Decode(document)
	if err != nil {
		t.Fatal(err)
	}
	step, err := defaults.Template(wf.Spec.TemplateDefaults, wf.GetTemplateByName("lint-and-guards-pass"))
	if err != nil {
		t.Fatal(err)
	}
	if len(step.InitContainers) != 0 || len(step.Sidecars) != 0 {
		t.Fatal("lint storage needs review for additional writers")
	}
	assertLintMounts(t, step.Container)
	volumes := map[string]core.Volume{}
	for _, volume := range append(wf.Spec.Volumes, step.Volumes...) {
		volumes[volume.Name] = volume
	}
	scratch := volumes["lint-tmp"]
	if scratch.EmptyDir == nil {
		t.Fatal("lint scratch must disappear with its Pod", scratch)
	}
	assertLintDirectories(t, step.Container)
}

func assertLintMounts(t *testing.T, container *core.Container) {
	t.Helper()
	mounts := map[string]core.VolumeMount{}
	for _, mount := range container.VolumeMounts {
		mounts[mount.MountPath] = mount
	}
	want := map[string]core.VolumeMount{
		"/cache/modules": {Name: "seed", MountPath: "/cache/modules", SubPath: "modules", ReadOnly: true},
		"/cache":         {Name: "cache", MountPath: "/cache"},
		"/tmp":           {Name: "lint-tmp", MountPath: "/tmp"},
		"/work/shared":   {Name: "work", MountPath: "/work/shared", ReadOnly: true},
	}
	if len(container.VolumeMounts) != len(want) || !reflect.DeepEqual(mounts, want) {
		t.Fatal("lint must write only the run cache and its own scratch", mounts)
	}
}

func assertLintDirectories(t *testing.T, container *core.Container) {
	t.Helper()
	env := map[string]string{}
	for _, variable := range container.Env {
		env[variable.Name] = variable.Value
	}
	for name, path := range map[string]string{
		"GOTMPDIR": "/tmp", "TMPDIR": "/tmp", "GOCACHE": "/cache/build",
		"GOMODCACHE": "/cache/modules", "GOLANGCI_LINT_CACHE": "/cache/golangci-lint",
	} {
		if env[name] != path {
			t.Fatal("lint temporary files and persistent caches overlap", name, env[name])
		}
	}
}

func assertLintSeed(t *testing.T, w *wf.Workflow, dir string) {
	t.Helper()
	analysis := filepath.Join(dir, "cache/golangci-lint/analysis")
	if err := os.WriteFile(analysis, []byte("linter analysis"), 0644); err != nil {
		t.Fatal(err)
	}
	runCacheSeedCommand(t, w, "cache-save", dir)
	if err := os.Remove(analysis); err != nil {
		t.Fatal(err)
	}
	runCacheSeedCommand(t, w, "cache-warm", dir)
	if body, err := os.ReadFile(analysis); err != nil || string(body) != "linter analysis" {
		t.Fatal("next run did not recover the linter analysis", string(body), err)
	}
}
