package service_test

import (
	"encoding/json"
	"github.com/oberthci/oberth/internal/publicerr"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestDirectHeldEndCursorAtInputLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := heldFixture(t)
		h := fixtureHold(runID)
		h.State, h.Actionable = "expired", false
		for i := range 257 {
			h.Generation = int64(i + 1)
			if err := f.s.ObserveHold(t.Context(), h); err != nil {
				t.Fatal(err)
			}
		}
		f.holds.setLive(runID, nil)
		q := apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 1}
		delivered := 0
		for i := range 10 {
			call, err := f.s.PrepareRunWait(t.Context(), workerCaller(), q)
			out, err := execute(t.Context(), call, err)
			if err != nil {
				t.Fatal("continuation rejected", i, err)
			}
			delivered += len(out.HoldEnds)
			if len(out.AfterHolds) > 256 {
				t.Fatal("unusable continuation", len(out.AfterHolds))
			}
			if i == 9 && (!out.TimedOut || len(out.HoldEnds) != 0 || delivered != 257) {
				t.Fatal("chain did not settle", out, delivered)
			}
			q.AfterHolds, q.HoldEndCursor = out.AfterHolds, out.HoldEndCursor
		}
	})
}

func TestDirectHoldEndCursorValidationAndCommitWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := heldFixture(t)
		_, err := f.s.PrepareRunWait(t.Context(), workerCaller(), apicontract.RunWaitArgs{ID: runID, Until: "held", HoldEndCursor: -1})
		requireCode(t, err, publicerr.InvalidInput)
		_, err = f.s.Service.PrepareWait(t.Context(), workerCaller(), apicontract.WaitArgs{ID: runID, HoldEndCursor: -1})
		requireCode(t, err, publicerr.InvalidInput)
		for _, q := range []apicontract.WaitArgs{{ID: runID, TimeoutS: 1, HoldEndCursor: 42}, {Repo: repository, SHA: head, TimeoutS: 1, HoldEndCursor: 42}} {
			call, err := f.s.Service.PrepareWait(t.Context(), workerCaller(), q)
			out, err := execute(t.Context(), call, err)
			if err != nil || !out.TimedOut || out.HoldEndCursor != 42 || len(out.HoldEnds) != 0 {
				t.Fatal(out, err)
			}
		}
		g, _, _ := observationHoldFixture(t)
		for name, args := range map[string]any{"run_wait": apicontract.RunWaitArgs{ID: runID, Until: "held", HoldEndCursor: -1}, "commit_wait": apicontract.WaitArgs{ID: runID, HoldEndCursor: 1}} {
			raw, _ := json.Marshal(args)
			_, err := g.s.CreateTask(t.Context(), workerCaller(), name, raw)
			requireCode(t, err, publicerr.InvalidInput)
		}
	})
}

func TestCommitWaitCursorSurvivesMissingRunTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		call, err := f.s.Service.PrepareWait(t.Context(), workerCaller(), apicontract.WaitArgs{Repo: repository, Ref: "main", HoldEndCursor: 42, TimeoutS: 1})
		out, err := execute(t.Context(), call, err)
		if err != nil || !out.TimedOut || out.Run != nil || out.HoldEndCursor != 42 {
			t.Fatal(out, err)
		}
	})
}
