package store

import (
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestZeroCycleAssistedNeverEvidence(t *testing.T) {
	s := testStore(t)
	_, input := accepted(t, s, "armed-seed")
	v := input.Prepared.View()
	v.RunID, v.Plan.Entries[0].HoldArmed = "armed-zero", true
	input.Prepared, input.Request.ReceiveID = sealView(t, v), "armed-zero"
	r, err := acceptForTest(t.Context(), s, input)
	requireOK(t, err)
	u := stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed, NativePhase: new(stepmodel.NativeSucceeded), ProjectCI: true}
	if err = s.Finish(t.Context(), stateport.Action{}, u); err == nil {
		t.Fatal("armed failure with zero cycles became CI evidence")
	}
	u.ProjectCI = false
	requireOK(t, s.Finish(t.Context(), stateport.Action{}, u))
	r, err = s.Run(t.Context(), r.ID)
	requireOK(t, err)
	if r.Origin.Assisted || !r.Origin.HoldExcluded || !r.Origin.HasAssistance() || r.Assistance.Count != 0 {
		t.Fatal("armed exclusion depends on intervention count", r.Origin, r.Assistance)
	}
	if err = s.PreparePublication(t.Context(), stateport.Action{Actor: "operator"}, publicationIntent(r)); err == nil {
		t.Fatal("zero-cycle Assisted run became publication evidence")
	}
}
