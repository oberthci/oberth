package stateport_test

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestUnconfirmedHoldUsesFullCycleSummary(t *testing.T) {
	runs := statefake.NewRuns(func() time.Time { return time.Unix(100, 0) })
	r := stateport.Run{}
	r.ID, r.Status, r.Origin.AssistRequested = "run", stepmodel.RunRunning, true
	r.Admission.Plan.Entries = []admissioncontract.PlanEntry{{Path: "build", HoldArmed: true}}
	for i := range 201 {
		r.Assistance.Cycles = append(r.Assistance.Cycles, model.AssistCycle{Step: "other", Sequence: int64(i + 1), Outcome: "expired"})
	}
	r.Assistance.Cycles[200].Step = "build"
	runs.SeedRun(r)
	r, err := runs.Run(t.Context(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Assistance.Cycles) != 200 || r.Assistance.StepOutcomes["build"] != "expired" {
		t.Fatal("fixture did not page cycles", r.Assistance)
	}
	if p := stateport.UnconfirmedHold(r, "build", nil); p != nil {
		t.Fatal("known old hold became an initial observation gap", p)
	}
}
