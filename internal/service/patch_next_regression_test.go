package service_test

import (
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestUnavailableSavedPatchPreservesTerminalAdvice(t *testing.T) {
	reason := stateport.AssistPatchExpired
	for _, class := range []stepmodel.FailureClass{stepmodel.FailureInfrastructure, stepmodel.FailureAuthor, ""} {
		t.Run(reason+"/"+string(class), func(t *testing.T) {
			f := setup(t)
			r := f.seed(stepmodel.RunFailed)
			nextSnapshot(&r)
			r.Origin.AssistRequested, r.Origin.Assisted = true, true
			r.FinishedAt = new(f.c.Now().Add(-stateport.AssistPatchRetention))
			r.Assistance = model.AssistHistory{Count: 1, Patch: model.AssistPatch{State: "sealed", Digest: head, Size: 9, Version: 1}}
			want := "oberth log " + runID
			if class != "" {
				r.Failure = &stepmodel.FailureRecord{Class: class}
				if class == stepmodel.FailureInfrastructure {
					want = "oberth run rerun " + runID
				} else {
					want = "git push oberth HEAD # run_resume " + runID
				}
			}
			f.store.native.SeedRun(r)
			f.holds.PatchFunc = func(context.Context, stateport.Run, apicontract.RunPatchArgs) (apicontract.RunPatch, error) {
				t.Fatal("expired patch advice must not read bytes")
				return apicontract.RunPatch{}, nil
			}
			for i, v := range savedPatchViews(t, f, r, caller()) {
				expected := want
				if i < 2 && class == stepmodel.FailureAuthor {
					expected = "oberth log " + r.ID
				}
				requireNextAdvice(t, v, expected)
				requireSavedPatchReason(t, v.Detail, reason)
			}
		})
	}
}

func requireSavedPatchReason(t *testing.T, detail, reason string) {
	t.Helper()
	if !strings.Contains(detail, reason) {
		t.Fatal("single view hides missing saved patch", detail)
	}
}
