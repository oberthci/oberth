package argoworkflow

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
)

func TestRestoreAdmissionPreservesStoredSeal(t *testing.T) {
	t.Parallel()
	p, err := prepareFixture(t.Context(), requestFor(t, simpleWorkflow()), submitPolicy(), identityHooks())
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var stored admissioncontract.PreparedView
	if err := json.Unmarshal(data, &stored); err != nil {
		t.Fatal(err)
	}
	restored, err := RestoreAdmission(stored)
	if err != nil || !reflect.DeepEqual(restored.View(), stored) {
		t.Fatal("stored seal changed", err)
	}
	for _, field := range []string{"digest", "spec_digest", "workflow", "grant", "absent"} {
		t.Run(field, func(t *testing.T) {
			checkChangedAdmission(t, stored, field)
		})
	}
}

func checkChangedAdmission(t *testing.T, stored admissioncontract.PreparedView, field string) {
	t.Helper()
	v := stored.Clone()
	switch field {
	case "digest":
		v.Digest = "changed"
	case "spec_digest":
		v.SpecDigest = "changed"
	case "workflow":
		v.Workflow.Spec.Entrypoint = "changed"
	case "grant":
		v.Grants = append(v.Grants, admissioncontract.GrantEvidence{})
	case "absent":
		v.Workflow = nil
	}
	if result, err := RestoreAdmission(v); err == nil || result != nil {
		t.Fatal("restored an inconsistent admission", result, err)
	}
}
