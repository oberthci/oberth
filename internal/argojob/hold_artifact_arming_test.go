package argojob_test

import (
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
)

func TestUnsafeArtifactInputsRemainOrdinaryUnarmedSteps(t *testing.T) {
	for _, kind := range []string{"container", "script"} {
		for _, layout := range []string{"optional mount", "mutable volume", "can remount"} {
			t.Run(kind+"/"+layout, func(t *testing.T) {
				w := fixtureWorkflow(kind)
				leaf := &w.Spec.Templates[0]
				leaf.Inputs.Artifacts = []wf.Artifact{{Name: "data", Path: "/inputs/data", ArtifactLocation: wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: "input"}}}}
				main := leaf.Container
				if leaf.Script != nil {
					main = &leaf.Script.Container
				}
				switch layout {
				case "optional mount":
					leaf.Inputs.Artifacts[0].Optional = true
				case "mutable volume":
					leaf.Volumes = []core.Volume{{Name: "work", VolumeSource: core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{}}}}
					main.VolumeMounts = []core.VolumeMount{{Name: "work", MountPath: "/inputs"}}
				case "can remount":
					main.SecurityContext = &core.SecurityContext{Capabilities: &core.Capabilities{Add: []core.Capability{"SYS_ADMIN"}}}
				}
				view := prepareDeadlineHold(t, w).View()
				entry := view.Plan.Entries[0]
				if entry.HoldArmed || entry.HoldEligible || entry.UnarmedReason() != "not armed: input data: "+layout {
					t.Fatal(entry)
				}
				if strings.Contains(strings.Join(holdCommand(view.Workflow.Spec.Templates[0]), " "), "oberth-hold") {
					t.Fatal("unsafe input step was still wrapped")
				}
			})
		}
	}
}
