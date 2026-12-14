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
			// A prior cycle distinguishes a gone hold from its first observation gap.
			r.Assistance.Cycles = []model.AssistCycle{{Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, NativeUID: r.Origin.NativeUID(), Generation: 1, Outcome: "expired"}}
			f.store.native.SeedRun(r)
			audits := len(f.store.native.Audits())
			_, inspectErr := inspect(t.Context())
			_, resumeErr := resume(t.Context())
			checkGoneHoldRefusal(t, inspectErr, "no active hold", model.HoldGoneRemedy)
			if status == stepmodel.RunFailed {
				checkGoneHoldRefusal(t, resumeErr, "failed run needs terminal resume", "Use the fix commit; omit step, from_step, pod UID, generation and note.")
			} else {
				checkGoneHoldRefusal(t, resumeErr, "no active hold", model.HoldGoneRemedy)
			}
			after, err := f.store.Run(t.Context(), runID)
			if err != nil || after.Revision != r.Revision || after.Origin.Assisted || after.Assistance.Count != 0 {
				t.Fatal("gone hold recorded assistance", after, err)
			}
			assertHoldRefusalWhen(t, f.store.native.Audits()[audits:], "no active hold", status != stepmodel.RunFailed)
		})
	}
}

func checkGoneHoldRefusal(t *testing.T, err error, reason, remedy string) {
	t.Helper()
	p := publicerr.Classify(err)
	if err == nil || p.Code() != publicerr.InvalidTransition || p.Reason() != reason || len(p.Reason()) > 40 || p.Remedy() != remedy || len(p.Remedy()) > 120 {
		t.Fatal("gone hold lost truthful guidance", err)
	}
}
