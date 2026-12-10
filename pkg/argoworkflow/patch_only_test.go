package argoworkflow

import (
	"encoding/json"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	core "k8s.io/api/core/v1"
	"testing"
)

func TestPatchOnlyArmsRestrictedSteps(t *testing.T) {
	for _, reason := range []string{"shared storage", "reads a secret"} {
		t.Run(reason, func(t *testing.T) {
			w := sharedStorageVolumeWorkflow("workflow PVC")
			if reason == "reads a secret" {
				w.Spec.Volumes = nil
				w.Spec.Templates[0].Container.VolumeMounts = nil
				w.Spec.Templates[0].Metadata.Annotations = map[string]string{SecretPathsAnnotation: "token"}
			}
			e := holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0]
			raw, _ := json.Marshal(e)
			var fields map[string]any
			_ = json.Unmarshal(raw, &fields)
			if !e.HoldEligible || e.HoldRefusal != "" || fields["hold_patch_only"] != reason {
				t.Fatalf("restricted step did not arm patch-only: %s", raw)
			}
		})
	}
}

func inspectionRefusal(e admissioncontract.PlanEntry) admissioncontract.HoldRefusal {
	if e.HoldPatchOnly != "" {
		return e.HoldPatchOnly
	}
	return e.HoldRefusal
}

func TestPatchOnlyKeepsOtherRefusals(t *testing.T) {
	for _, shape := range []string{"probe", "source mount", "consumed result", "remount"} {
		w := sharedStorageVolumeWorkflow("workflow PVC")
		switch shape {
		case "remount":
			w.Spec.Templates[0].Container.SecurityContext = &core.SecurityContext{Capabilities: &core.Capabilities{Add: []core.Capability{"SYS_ADMIN"}}}
		case "probe":
			w.Spec.Templates[0].Container.ReadinessProbe = &core.Probe{}
		case "source mount":
			w.Spec.Templates[0].Container.VolumeMounts[0].MountPath = "/work/src/cache"
		case "consumed result":
			w.Spec.Templates[0].Metadata.Annotations = map[string]string{SecretPathsAnnotation: "token"}
			w.Spec.Arguments.Parameters = []wf.Parameter{{Name: "result", Value: wf.AnyStringPtr("{{steps.main.outputs.result}}")}}
		}
		e := holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0]
		if e.HoldEligible || e.HoldPatchOnly != "" || len(e.HoldRefusal) > 40 {
			t.Fatal(shape, e)
		}
	}
}

func TestPatchOnlySourceMountScope(t *testing.T) {
	for _, actor := range []string{"ordinary init", "sidecar"} {
		w := sharedStorageVolumeWorkflow("workflow PVC")
		other := wf.UserContainer{Container: core.Container{VolumeMounts: []core.VolumeMount{{Name: "cache", MountPath: "/work"}}}}
		if actor == "ordinary init" {
			w.Spec.Templates[0].InitContainers = []wf.UserContainer{other}
		} else {
			w.Spec.Templates[0].Sidecars = []wf.UserContainer{other}
		}
		e := holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0]
		if !e.HoldEligible || e.HoldPatchOnly != "shared storage" {
			t.Fatal("another container's mount changed main source scope", actor, e)
		}
	}
}
