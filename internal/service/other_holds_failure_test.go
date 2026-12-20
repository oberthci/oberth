package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	ports "github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
)

type failingOffers struct{ service.HoldStore }

func (failingOffers) UnclaimedHolds(context.Context, string, string, []model.HeldNotice) ([]int, error) {
	return nil, errors.New("offer read failed")
}

// The line about other holds is extra. Its reads cannot fail an action that happened.
func TestOtherHoldsFailureKeepsTheAnswer(t *testing.T) {
	for _, read := range []string{"store", "live list"} {
		for _, action := range []string{"claim", "exec", "patch", "resume"} {
			t.Run(read+"/"+action, func(t *testing.T) { checkOtherHoldsFailure(t, read, action) })
		}
	}
}

func checkOtherHoldsFailure(t *testing.T, read, action string) {
	t.Helper()
	f, _, h := observationHoldFixture(t)
	h.OpenBy = f.c.Now().Add(time.Minute)
	sibling := h
	sibling.Step, sibling.NodeID, sibling.PodUID = "other", "other-node", "other-pod"
	acted := false
	holds := f.c.Holds.(ports.HoldExecFuncs)
	holds.PickupFunc = func(context.Context, stateport.Run, model.LiveHold, *int64) (time.Time, error) {
		acted = true
		return h.OpenBy, nil
	}
	f.c.Holds = holds
	f.holds.Listing = func(context.Context, stateport.Run) ([]model.LiveHold, error) {
		if acted && read == "live list" {
			return nil, errors.New("live list failed")
		}
		return []model.LiveHold{h, sibling}, nil
	}
	f.holds.Execute = func(context.Context, stateport.Run, model.LiveHold, apicontract.RunHoldExecArgs) (apicontract.ExecResult, error) {
		acted = true
		return apicontract.ExecResult{Stdout: "done"}, nil
	}
	f.holds.PatchFunc = func(context.Context, stateport.Run, apicontract.RunPatchArgs) (apicontract.RunPatch, error) {
		acted = true
		return apicontract.RunPatch{Available: true, Patch: "done"}, nil
	}
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		if _, err := q.BeforeResume(ctx); err != nil {
			return err
		}
		acted = true
		return q.BeforeDispatch(ctx)
	}
	if read == "store" {
		f.c.HoldStore = failingOffers{f.c.HoldStore}
	}
	var reported []error
	f.c.OnError = func(err error) { reported = append(reported, err) }
	f.restart(t)
	line, err := repairAnswer(t, f, h, action)
	if err != nil || !acted || line != "" {
		t.Fatal("a failed extra read changed the answer", acted, line, err)
	}
	if len(reported) != 1 {
		t.Fatal("the failed read was not reported once", reported)
	}
}

func repairAnswer(t *testing.T, f *fixture, h model.LiveHold, action string) (string, error) {
	t.Helper()
	ctx, c := t.Context(), holdWorker()
	switch action {
	case "claim":
		call, err := f.s.PrepareRunHoldClaim(ctx, c, apicontract.RunHoldClaimArgs{ID: runID, Step: h.Step, HoldGeneration: h.Generation})
		out, err := execute(ctx, call, err)
		return out.OtherOpenHolds, err
	case "exec":
		call, err := f.s.PrepareRunHoldExec(ctx, c, apicontract.RunHoldExecArgs{ID: runID, Step: h.Step, Argv: []string{"true"}})
		out, err := execute(ctx, call, err)
		return out.OtherOpenHolds, err
	case "patch":
		call, err := f.s.PrepareRunPatch(ctx, c, apicontract.RunPatchArgs{ID: runID, Step: h.Step})
		out, err := execute(ctx, call, err)
		return out.OtherOpenHolds, err
	default:
		call, err := f.s.PrepareRunResume(ctx, c, apicontract.RunResumeArgs{ID: runID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation})
		out, err := execute(ctx, call, err)
		return out.OtherOpenHolds, err
	}
}
