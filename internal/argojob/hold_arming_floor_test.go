package argojob_test

import (
	"os"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
)

func TestHoldArmingFloor(t *testing.T) {
	for _, tc := range []struct {
		fixture string
		total   int
		armed   int
	}{
		{"go-tools-init-mirror", 5, 5},
		{"artifact-chains", 4, 4},
		{"secret-producers", 5, 2},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			document, err := os.ReadFile("testdata/hold-arming/" + tc.fixture + ".yaml")
			compositionOK(t, err)
			view := prepareDeadlineDocument(t, document).View()
			checkArmingFloor(t, view.Plan, tc.armed, tc.total)
			if tc.fixture == "secret-producers" {
				checkSecretProducerArming(t, view.Plan)
			}
			checkArmedWrappers(t, view)
		})
	}
}

func checkArmingFloor(t *testing.T, plan admissioncontract.Plan, wantArmed, wantTotal int) {
	t.Helper()
	armed := 0
	for _, entry := range plan.Entries {
		if entry.HoldArmed {
			armed++
		}
		t.Logf("%s: armed=%t reason=%q", entry.Path, entry.HoldArmed, entry.HoldRefusal)
	}
	t.Logf("%d/%d armed steps", armed, len(plan.Entries))
	if armed != wantArmed || len(plan.Entries) != wantTotal {
		t.Errorf("arming floor changed: got %d/%d, want %d/%d", armed, len(plan.Entries), wantArmed, wantTotal)
	}
}

func checkArmedWrappers(t *testing.T, view admissioncontract.PreparedView) {
	t.Helper()
	for _, template := range view.Workflow.Spec.Templates {
		if template.Container != nil && strings.Contains(strings.Join(template.Container.Command, " "), "oberth-hold") != templateArmed(view.Plan, template.Name) {
			t.Fatal("hold wrapper disagrees with final armed plan", template.Name)
		}
	}
}

func checkSecretProducerArming(t *testing.T, plan admissioncontract.Plan) {
	t.Helper()
	for _, entry := range plan.Entries {
		secret := entry.Name == "policy" || entry.Name == "archive" || entry.Name == "verify"
		if secret == entry.HoldArmed || secret != entry.SecretRoute {
			t.Fatal("secret lineage or independent safe branch armed incorrectly", entry)
		}
		if secret && entry.Name != "policy" && entry.HoldRefusal != "input from a secret step" {
			t.Fatal("secret producer lost its typed refusal", entry)
		}
	}
}

func templateArmed(plan admissioncontract.Plan, name string) bool {
	for _, entry := range plan.Entries {
		if entry.Template == name && entry.HoldArmed {
			return true
		}
	}
	return false
}
