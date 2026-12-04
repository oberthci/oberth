package service_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHoldReportWarningVisibleOnRunGet(t *testing.T) {
	for _, terminal := range []bool{false, true} {
		f := heldFixture(t)
		r, err := f.store.Run(t.Context(), runID)
		if err != nil {
			t.Fatal(err)
		}
		if terminal {
			r.Status = stepmodel.RunFailed
		}
		r.Detail = "private storage error containing credential-like data"
		f.store.native.SeedRun(r)
		steps := stateport.PlanSteps(r.Admission.Plan, nil)
		p := stateport.Progress{Steps: steps, Diagnostic: &stepmodel.NativeDiagnostic{HoldReportUnavailable: true}}
		if err := f.store.native.SaveProgress(t.Context(), runID, p); err != nil {
			t.Fatal(err)
		}
		got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
		if err != nil || !strings.Contains(got.Detail, "Hold result reporting unavailable; assistance outcomes may be incomplete.") || strings.Contains(got.Detail, "credential-like") {
			t.Fatal("run_get hid receipt health or exposed raw error", got.Detail, err)
		}
		p.Diagnostic = nil
		if err := f.store.native.SaveProgress(t.Context(), runID, p); err != nil {
			t.Fatal(err)
		}
		got, err = f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
		if err != nil || strings.Contains(got.Detail, "Hold result reporting unavailable") {
			t.Fatal("recovered hold reporting retained warning", got.Detail, err)
		}
	}
}
