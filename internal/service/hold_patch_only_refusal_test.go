package service_test

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestPatchOnlyExecRefusalAudit(t *testing.T) {
	f := heldFixture(t)
	f.holds.Preflight = func() error {
		return publicerr.New(publicerr.InvalidTransition, "patch-only hold: exec disabled", "Push the fix in a commit.", nil)
	}
	h := fixtureHold(runID)
	call, err := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{ID: runID, Step: h.Step, Argv: []string{"true"}, Reason: "inspect fixture"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = call(t.Context()); err == nil {
		t.Fatal("exec allowed")
	}
	for _, row := range f.store.native.Audits() {
		var record map[string]any
		if json.Unmarshal([]byte(row.Details), &record) == nil && record["RefusalReason"] == "patch-only hold: exec disabled" {
			if record["patch_only"] != true {
				t.Fatal("missing patch_only", row.Details)
			}
			return
		}
	}
	t.Fatal("missing refusal")
}
