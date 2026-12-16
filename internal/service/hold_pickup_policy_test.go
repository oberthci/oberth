package service_test

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestDefaultHoldPickupPolicy(t *testing.T) {
	for _, read := range []string{"list", "log"} {
		for _, role := range []string{"pusher", "other agent", "admin", "explicit other agent"} {
			t.Run(read+"/"+role, func(t *testing.T) { checkDefaultHoldPickup(t, read, role) })
		}
	}
}

func checkDefaultHoldPickup(t *testing.T, read, role string) {
	t.Helper()
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Origin.AssistDefault, r.Origin.Actor = true, "another-pusher"
	switch role {
	case "pusher":
		r.Origin.Actor = caller().Identity
	case "admin":
		a := caller()
		a.Admin = true
		f.store.Actors[a.Fingerprint] = a
	case "explicit other agent":
		r.Origin.AssistDefault = false
	}
	f.store.native.SeedRun(r)
	h := fixtureHold(runID)
	h.State = "held"
	f.holds.setLive(runID, []model.LiveHold{h})
	if read == "list" {
		call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
		if _, err = execute(t.Context(), call, err); err != nil {
			t.Fatal("visible hold read refused", err)
		}
	} else {
		f.logs.ReadFunc = func(context.Context, stateport.Run, apicontract.RunLogsArgs) (apicontract.LogResult, error) {
			return apicontract.LogResult{Content: "original failure\n", Selection: logcontract.Selector{Step: h.Step, StepSet: true}}, nil
		}
		call, err := f.s.PrepareRunLogs(t.Context(), workerCaller(), apicontract.RunLogsArgs{ID: runID, Step: h.Step})
		if _, err = execute(t.Context(), call, err); err != nil {
			t.Fatal("visible log read refused", err)
		}
	}
	// A log read opens the hold only for the run's pusher; admins and other agents only look.
	want := ""
	if role == "pusher" && read == "log" {
		want = "picked-up"
	}
	assistState(t, f, want)
}
