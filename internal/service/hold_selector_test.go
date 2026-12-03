package service_test

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestUnknownHoldStepNamesUseSelectorRemedy(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"exec", "resume", "abandon"} {
		t.Run(action, func(t *testing.T) {
			f := heldFixture(t)
			r, err := f.store.Run(t.Context(), runID)
			if err != nil {
				t.Fatal(err)
			}
			audits := len(f.store.native.Audits())
			err = callWithUnknownHoldStep(t, f, action)
			p := publicerr.Classify(err)
			if err == nil || p.Code() != publicerr.InvalidInput || p.Reason() != "No hold matches the selected step." || p.Remedy() != "List the run's active holds and use a step name exactly as listed." {
				t.Fatal("unknown step lost selector guidance", err)
			}
			after, err := f.store.Run(t.Context(), runID)
			if err != nil || after.Revision != r.Revision || after.Assistance.Count != 0 || after.Origin.Assisted || len(f.store.native.Audits()) != audits {
				t.Fatal("unknown step recorded assistance", after, err)
			}
			f.holds.setLive(runID, []model.LiveHold{})
			checkGoneHoldRefusal(t, callWithUnknownHoldStep(t, f, action))
		})
	}
}

func callWithUnknownHoldStep(t *testing.T, f *fixture, action string) error {
	t.Helper()
	switch action {
	case "exec":
		call, err := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{ID: runID, Step: "wrong-template-name", Argv: []string{"true"}})
		return invokeUnknownHold(t.Context(), call, err)
	case "resume":
		h := fixtureHold(runID)
		call, err := f.s.PrepareRunResume(t.Context(), workerCaller(), apicontract.RunResumeArgs{ID: runID, Step: "wrong-template-name", PodUID: h.PodUID, HoldGeneration: h.Generation})
		return invokeUnknownHold(t.Context(), call, err)
	default:
		call, err := f.s.PrepareRunHoldAbandon(t.Context(), workerCaller(), apicontract.RunHoldAbandonArgs{ID: runID, Step: "wrong-template-name"})
		return invokeUnknownHold(t.Context(), call, err)
	}
}

func invokeUnknownHold[T any](ctx context.Context, call apicontract.Call[T], err error) error {
	if err != nil {
		return err
	}
	_, err = call(ctx)
	return err
}
