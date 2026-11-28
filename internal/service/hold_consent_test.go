package service_test

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestHoldConsentScope(t *testing.T) {
	f := heldFixture(t)
	list, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	shown, err := list(t.Context())
	if err != nil || len(shown.Holds) != 1 {
		t.Fatal(shown, err)
	}
	q := apicontract.RunHoldExecArgs{ID: runID, Step: "build", Argv: []string{"pwd"}, TimeoutS: 60}
	inspect, err := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), q)
	if err != nil {
		t.Fatal(err)
	}
	current := fixtureHold(runID)
	current.PodUID, current.PodName = "pod-b", "replacement"
	f.holds.setLive(runID, []model.LiveHold{current})
	calls := 0
	f.holds.Execute = func(_ context.Context, _ stateport.Run, h model.LiveHold, got apicontract.RunHoldExecArgs) (apicontract.ExecResult, error) {
		calls++
		if h.PodUID != current.PodUID || h.PodUID == shown.Holds[0].PodUID || got.Step != q.Step || got.TimeoutS != q.TimeoutS {
			t.Fatal("dispatch did not bind the currently selected hold", h, got)
		}
		return apicontract.ExecResult{Stdout: "current hold"}, nil
	}
	if _, err := inspect(t.Context()); err != nil || calls != 1 {
		t.Fatal("current-step consent did not execute once", calls, err)
	}
}
