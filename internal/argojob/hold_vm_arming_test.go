package argojob_test

import (
	"os"
	"testing"

	"github.com/oberthci/oberth/pkg/argoworkflow"
)

func TestHoldVMArmingFloor(t *testing.T) {
	for _, tc := range []struct {
		file                  string
		armed, total, storage int
	}{
		{"../../.oberth/walk-vm.yaml", 0, 11, 5},
		{"../../.oberth/build.yaml", 0, 5, 4},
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
			checkArmingFloor(t, view.Plan, tc.armed, tc.total)
			storage := 0
			for _, entry := range view.Plan.Entries {
				if entry.HoldRefusal == "shared storage" {
					storage++
				}
			}
			if storage != tc.storage {
				t.Fatal("shared storage refusal count changed", storage, tc.storage)
			}
			checkArmedWrappers(t, view)
		})
	}
}
