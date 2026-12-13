package service_test

import (
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestUnavailableSavedPatchPreservesTerminalAdvice(t *testing.T) {
	for _, reason := range []string{stateport.AssistPatchExpired, stateport.AssistPatchSourceGone, stateport.AssistPatchUnavailable} {
		for _, class := range []stepmodel.FailureClass{stepmodel.FailureInfrastructure, stepmodel.FailureAuthor, ""} {
			t.Run(reason+"/"+string(class), func(t *testing.T) {
				f := setup(t)
				r := f.seed(stepmodel.RunFailed)
				nextSnapshot(&r)
				r.Origin.AssistRequested, r.Origin.Assisted = true, true
				r.FinishedAt = new(f.c.Now())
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
					return apicontract.RunPatch{}, publicerr.New(publicerr.InvalidTransition, reason, "Read the run log.", nil)
				}
				for _, v := range readNextViews(t, f, r) {
					requireNextAdvice(t, v, want)
					requireSavedPatchReason(t, v.Detail, reason)
				}
			})
		}
	}
}

func requireSavedPatchReason(t *testing.T, detail, reason string) {
	t.Helper()
	if !strings.Contains(detail, reason) {
		t.Fatal("single view hides missing saved patch", detail)
	}
}
