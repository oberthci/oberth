package argojob_test

import (
	"slices"
	"testing"

	"github.com/oberthci/oberth/pkg/argoworkflow"
	core "k8s.io/api/core/v1"
)

func TestPatchOnlyNativeArming(t *testing.T) {
	for _, reason := range []string{"shared storage", "reads a secret"} {
		t.Run(reason, func(t *testing.T) {
			w := sharedStorageWorkflow("container", "main", "writable")
			if reason == "reads a secret" {
				w.Spec.Volumes = nil
				w.Spec.Templates[0].Container.VolumeMounts = nil
				w.Spec.Templates[0].Name = "lint-and-guards-pass"
				w.Spec.Entrypoint = "lint-and-guards-pass"
				w.Spec.Templates[0].Metadata.Annotations = map[string]string{argoworkflow.SecretPathsAnnotation: "oberth/policy/names"}
				w.Spec.Templates[0].Container.Command = []string{"oberth", "secretstore", "exec"}
				w.Spec.Templates[0].Container.Args = []string{"--", "false"}
			}
			view := prepareDeadlineHold(t, w).View()
			e := view.Plan.Entries[0]
			if !e.HoldArmed || !e.HoldEligible || string(e.HoldPatchOnly) != reason || e.HoldRefusal != "" {
				t.Fatal(e)
			}
			main := view.Workflow.Spec.Templates[0].Container
			if !slices.ContainsFunc(main.Env, func(v core.EnvVar) bool { return v.Name == "OBERTH_HOLD_PATCH_ONLY" && v.Value == "1" }) {
				t.Fatal("native helper can inspect restricted hold")
			}
			if reason == "shared storage" && (len(main.VolumeMounts) < 1 || main.VolumeMounts[0].ReadOnly) {
				t.Fatal("normal writable cache mount changed")
			}
		})
	}
}
