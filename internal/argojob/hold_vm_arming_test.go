package argojob_test

import (
	"os"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	"github.com/oberthci/oberth/pkg/argoworkflow/defaults"
)

func TestHoldVMArmingFloor(t *testing.T) {
	for _, tc := range []struct {
		file                  string
		armed, total, storage int
	}{
		{"../../.oberth/walk-vm.yaml", 5, 13, 2},
		{"../../.oberth/build.yaml", 25, 28, 2},
		{"testdata/hold-arming/vm-matrix.yaml", 2, 4, 0},
	} {
		t.Run(tc.file, func(t *testing.T) {
			document, err := os.ReadFile(tc.file)
			compositionOK(t, err)
			policy := argoworkflow.Policy{ServerNamespace: "oberth", ArgoNamespace: "ci", SecretstoreAddress: secretDelivery().Address,
				PVCClaims: map[string]bool{"build-cache": true, "build-lint-cache": true, "walk-cache": true},
				Capability: &argoworkflow.Capability{Namespace: "oberth-walk", ServiceAccount: "resources", ResourceKinds: []argoworkflow.ResourceKind{
					{APIVersion: "v1", Kind: "PersistentVolumeClaim", Actions: []string{"create", "delete"}},
					{APIVersion: "batch/v1", Kind: "Job", Actions: []string{"create", "delete"}},
					{APIVersion: "kubevirt.io/v1", Kind: "VirtualMachineInstance", Actions: []string{"create", "delete"}},
				}}}
			view := prepareArmingDocument(t, document, policy).View()
			if tc.file == "../../.oberth/walk-vm.yaml" {
				for _, name := range []string{"guest-pin", "key", "walk"} {
					checkReadonlyWalkCache(t, view.Workflow, name)
				}
			}
			storage := 0
			for _, entry := range view.Plan.Entries {
				if entry.HoldRefusal == "shared storage" {
					storage++
				}
			}
			checkArmingFloor(t, view.Plan, tc.armed, tc.total)
			if storage != tc.storage {
				t.Fatal("shared storage refusal count changed", storage, tc.storage)
			}
			checkArmedWrappers(t, view)
		})
	}
}

func checkReadonlyWalkCache(t *testing.T, w *wf.Workflow, name string) {
	t.Helper()
	step, err := defaults.Template(w.Spec.TemplateDefaults, w.GetTemplateByName(name))
	compositionOK(t, err)
	for _, mount := range step.Container.VolumeMounts {
		if mount.Name == "cache" && mount.MountPath == "/cache" && mount.ReadOnly {
			return
		}
	}
	t.Fatal("nonwriter must mount cache read-only", name)
}
