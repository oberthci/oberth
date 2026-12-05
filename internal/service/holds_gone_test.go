package service_test

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestGoneHoldActionsUseStatusRemedy(t *testing.T) {
	t.Parallel()
	for _, status := range []stepmodel.RunStatus{stepmodel.RunQueued, stepmodel.RunRunning, stepmodel.RunFailed} {
		t.Run(string(status), func(t *testing.T) {
			f := heldFixture(t)
			h := fixtureHold(runID)
			inspect, err := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{ID: runID, Step: h.Step, Argv: []string{"repair"}})
			if err != nil {
				t.Fatal(err)
			}
			resume, err := f.s.PrepareRunResume(t.Context(), workerCaller(), apicontract.RunResumeArgs{ID: runID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation})
			if err != nil {
				t.Fatal(err)
			}
			f.holds.Execute = func(context.Context, stateport.Run, model.LiveHold, apicontract.RunHoldExecArgs) (apicontract.ExecResult, error) {
				t.Fatal("gone hold reached inspection")
				return apicontract.ExecResult{}, nil
			}
			f.holds.ResumeFunc = func(context.Context, stateport.Run, model.LiveHold, service.HoldResumption) error {
				t.Fatal("gone hold reached resumption")
				return nil
			}
			f.holds.setLive(runID, nil)
			r, err := f.store.Run(t.Context(), runID)
			if err != nil {
				t.Fatal(err)
			}
			r.Status = status
			f.store.native.SeedRun(r)
			audits := len(f.store.native.Audits())
			_, inspectErr := inspect(t.Context())
			_, resumeErr := resume(t.Context())
			for _, err := range []error{inspectErr, resumeErr} {
				checkGoneHoldRefusal(t, err)
			}
			after, err := f.store.Run(t.Context(), runID)
			if err != nil || after.Revision != r.Revision || after.Origin.Assisted || after.Assistance.Count != 0 {
				t.Fatal("gone hold recorded assistance", after, err)
			}
			assertHoldRefusalWhen(t, f.store.native.Audits()[audits:], "Selected hold is no longer available.", status != stepmodel.RunFailed)
		})
	}
}

func checkGoneHoldRefusal(t *testing.T, err error) {
	t.Helper()
	p := publicerr.Classify(err)
	if err == nil || p.Code() != publicerr.InvalidTransition || p.Reason() != "Selected hold is no longer available." || len(p.Reason()) > 40 || p.Remedy() != "List holds; if none remain, read the run status." || len(p.Remedy()) > 120 {
		t.Fatal("gone hold lost truthful guidance", err)
	}
}
