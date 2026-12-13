package argoworkflow

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"

	"github.com/oberthci/oberth/pkg/argoworkflow/defaults"
)

func TestOwnBuildCheckArtifactsUseWritableRunCache(t *testing.T) {
	w := cacheSeedWorkflow(t, "build")
	for _, name := range []string{"go", "store-check", "lint-and-guards-pass"} {
		t.Run(name, func(t *testing.T) {
			step, err := defaults.Template(w.Spec.TemplateDefaults, w.GetTemplateByName(name))
			if err != nil {
				t.Fatal(err)
			}
			env := map[string]string{}
			for _, variable := range step.Container.Env {
				env[variable.Name] = variable.Value
			}
			if env["CHECK_ARTIFACTS"] != "/cache/check" {
				t.Fatal("check artifacts must stay outside the source checkout", env["CHECK_ARTIFACTS"])
			}
			volume := "cache"
			if name == "lint-and-guards-pass" {
				volume = "lint-cache"
			}
			mount := cacheSeedMount(t, step.Container, volume)
			if mount.MountPath != "/cache" || mount.ReadOnly {
				t.Fatal("check artifacts need a writable run cache", mount)
			}
		})
	}
}

func TestOwnBuildKeepsFailedWorkspaceForTerminalResume(t *testing.T) {
	w := cacheSeedWorkflow(t, "build")
	if len(w.Spec.VolumeClaimTemplates) != 3 {
		t.Fatal("own build workspace claim inventory changed", len(w.Spec.VolumeClaimTemplates))
	}
	if w.Spec.GetVolumeClaimGC().GetStrategy() != wf.VolumeClaimGCOnSuccess {
		t.Fatal("completion GC would disable terminal resume on the own build workspace")
	}
	if w.Spec.PodGC != nil {
		t.Fatal("own build Pod deletion must wait for archive collection", w.Spec.PodGC)
	}
}
