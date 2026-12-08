package argoworkflow

import (
	"os"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/pkg/argoworkflow/defaults"
	core "k8s.io/api/core/v1"
)

func TestBuildLintStorageIsIsolated(t *testing.T) {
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
	cache, scratch := volumes["lint-cache"], volumes["lint-tmp"]
	if cache.PersistentVolumeClaim == nil || cache.PersistentVolumeClaim.ClaimName != "build-lint-cache" {
		t.Fatal("lint must use a separate persistent cache claim", cache)
	}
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
		"/cache":         {Name: "lint-cache", MountPath: "/cache"},
		"/tmp":           {Name: "lint-tmp", MountPath: "/tmp"},
		"/work/shared":   {Name: "work", MountPath: "/work/shared", ReadOnly: true},
		"/usr/local/bin": {Name: "work", MountPath: "/usr/local/bin", SubPath: "python/bin", ReadOnly: true},
		"/usr/local/lib": {Name: "work", MountPath: "/usr/local/lib", SubPath: "python/lib", ReadOnly: true},
	}
	if len(container.VolumeMounts) != len(want) || !reflect.DeepEqual(mounts, want) {
		t.Fatal("lint must write only its private caches and Pod-local scratch", mounts)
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
