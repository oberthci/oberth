package service_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPatchOnlyHoldKeepsWithheldReason(t *testing.T) {
	for _, unknown := range []bool{false, true} {
		t.Run(map[bool]string{false: "known", true: "unknown"}[unknown], func(t *testing.T) {
			f := heldFixture(t)
			claimCurrentHold(t, f)
			r, err := f.store.Run(t.Context(), runID)
			if err != nil {
				t.Fatal(err)
			}
			e := &r.Admission.Plan.Entries[0]
			e.CredentialIntent = true
			e.CredentialReason = admissioncontract.CredentialWithheldReason
			e.HoldPatchOnly = "reads a secret"
			f.store.native.SeedRun(r)
			h := fixtureHold(runID)
			h.AvailabilityUnknown = unknown
			steps, err := f.store.native.Steps(t.Context(), runID)
			if err != nil {
				t.Fatal(err)
			}
			steps[0].Detail = "private native diagnostic"
			f.store.native.SeedSteps(runID, steps)
			f.holds.setLive(runID, []model.LiveHold{h})
			got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
			if err != nil || got.Steps[0].DisplayReason != admissioncontract.CredentialWithheldReason || !strings.Contains(got.Steps[0].Detail, "armed: patch-only") {
				t.Fatal("withholding or patch-only fact lost", got, err)
			}
			if got.Steps[0].AssistState != "opened" {
				t.Fatal("credential qualification ended live assistance", got.Steps[0])
			}
			if !unknown && got.Steps[0].Status != stepmodel.StepHeld {
				t.Fatal("known hold became unknown", got.Steps[0])
			}
			checkPatchOnlyHoldDisclosure(t, f)
		})
	}
}

func checkPatchOnlyHoldDisclosure(t *testing.T, f *fixture) {
	t.Helper()
	scoped, err := f.s.RunGet(t.Context(), workerCaller().Actor, viewQuery{ID: runID})
	raw, _ := json.Marshal(scoped)
	if err != nil || (strings.Contains(string(raw), "private native diagnostic") || strings.Contains(string(raw), "HoldAvailabilityUnknown")) {
		t.Fatal("scoped reader saw private detail", err)
	}
}
