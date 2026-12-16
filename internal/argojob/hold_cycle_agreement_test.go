package argojob_test

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
)

func TestHoldClosedCycleReadActionAgreement(t *testing.T) {
	for _, outcome := range []string{"open", "abandoned", "expired", "canceled", "lost", "unknown", "passed", "failed"} {
		for _, action := range []string{"exec", "resume"} {
			t.Run(outcome+"/"+action, func(t *testing.T) { checkHoldCycleAgreement(t, outcome, action) })
		}
	}
}

func checkHoldCycleAgreement(t *testing.T, outcome, action string) {
	t.Helper()
	f := liveResume(t)
	f.pods.ExecFunc = actionableTransport(f, 1)
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	h := f.request.Hold
	c := model.AssistCycle{RunID: r.ID, Step: h.Step, Sequence: 1, Generation: h.Generation, NativeUID: f.request.Binding.Workflow.UID, NodeID: h.NodeID, PodUID: h.PodUID, Outcome: outcome, StartedAt: h.HeldSince}
	if outcome != "open" {
		c.FinishedAt = new(f.config.Now())
	}
	r.Assistance.Cycles = []model.AssistCycle{c}
	owner.SeedRun(r)
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	rows, err := e.LiveHolds(t.Context(), r)
	compositionOK(t, err)
	if len(rows) != 1 {
		t.Fatal(rows)
	}
	f.request.Hold = rows[0]
	accepted := false
	if action == "resume" {
		err = e.HoldResume(t.Context(), f.request)
		accepted = f.writes > 0
	} else {
		_, err = e.HoldExec(t.Context(), argojob.HoldExecRequest{Binding: f.request.Binding, Hold: rows[0], Command: []string{"true"}, BeforeExec: func(context.Context) error { accepted = true; return nil }})
	}
	ready := outcome == "open"
	if rows[0].Actionable != ready || (err == nil) != ready || accepted != ready {
		t.Fatal("read/action disagreement", rows[0], accepted, err)
	}
	if !ready && publicerr.Classify(err).Reason() != "hold cycle closed" {
		t.Fatal("closed cycle refusal lost cause", err)
	}
}

func TestHoldReleasePendingReadActionAgreement(t *testing.T) {
	for _, action := range []string{"exec", "resume"} {
		t.Run(action, func(t *testing.T) {
			f := liveResume(t)
			f.pods.ExecFunc = actionableTransport(f, 1)
			owner := f.config.Runs.(*statefake.Runs)
			r, err := owner.Run(t.Context(), f.request.Binding.RunID)
			compositionOK(t, err)
			h := f.request.Hold
			q := stateport.HoldAction{RunID: r.ID, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Revision: r.Revision, Kind: "cycle", Category: "infra", Cycle: &stateport.AssistCycleChange{Operation: "abandon", NativeUID: r.Origin.NativeUID(), Generation: h.Generation}}
			compositionOK(t, owner.Assist(t.Context(), stateport.Action{Actor: "operator"}, q))
			e := newTestExecutor(t, f.config)
			compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
			rows, err := e.LiveHolds(t.Context(), r)
			compositionOK(t, err)
			remedy := "Retry run_hold_abandon for this step to finish releasing the hold."
			if len(rows) != 1 || rows[0].Actionable || rows[0].Reason != "hold release pending" || rows[0].Remedy != remedy {
				t.Fatal("pending release hidden", rows)
			}
			f.request.Hold = rows[0]
			accepted := false
			if action == "resume" {
				err = e.HoldResume(t.Context(), f.request)
				accepted = f.writes > 0
			} else {
				_, err = e.HoldExec(t.Context(), argojob.HoldExecRequest{Binding: f.request.Binding, Hold: rows[0], Command: []string{"true"}, BeforeExec: func(context.Context) error { accepted = true; return nil }})
			}
			if accepted || publicerr.Classify(err).Reason() != "hold release pending" || publicerr.Classify(err).Remedy() != remedy {
				t.Fatal("pending release allowed another action", accepted, err)
			}
		})
	}
}
