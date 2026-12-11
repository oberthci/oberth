package service_test

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	ports "github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHoldReadPickupBoundary(t *testing.T) {
	for _, kind := range []string{"get", "list", "log", "logs"} {
		for _, role := range []string{"viewer", "admin viewer", "agent", "default owner", "default other"} {
			t.Run(kind+"/"+role, func(t *testing.T) {
				checkHoldReadBoundary(t, kind, role)
			})
		}
	}
}

func checkHoldReadBoundary(t *testing.T, kind, role string) {
	t.Helper()
	f, h := pickupReadFixture(t)
	configurePickupReader(t, f, role)
	r := mustFixtureRun(t, f)
	pickups := 0
	holds := f.c.Holds.(ports.HoldExecFuncs)
	holds.PickupFunc = func(_ context.Context, got stateport.Run, selected model.LiveHold) error {
		if got.ID != r.ID || selected.HeldNotice != h.HeldNotice {
			t.Fatal("pickup changed hold binding", got.ID, selected)
		}
		pickups++
		return nil
	}
	f.c.Holds = holds
	f.restart(t)
	readHeldRun(t, f, kind, h.Step)
	want := 0
	if (kind == "log" || kind == "logs") && (role == "agent" || role == "default owner") {
		want = 1
	}
	after := mustFixtureRun(t, f)
	if pickups != want || len(after.Assistance.Cycles) != want || after.Origin.Assisted != (want == 1) {
		t.Fatalf("pickups=%d cycles=%+v assisted=%v, want %d", pickups, after.Assistance.Cycles, after.Origin.Assisted, want)
	}
}

func configurePickupReader(t *testing.T, f *fixture, role string) {
	t.Helper()
	a := caller()
	a.Admin = role == "admin viewer"
	a.Scope = nil // Internal authority represents all repositories with nil scope.
	f.store.Actors[a.Fingerprint] = a
	f.store.Policies[a.Fingerprint] = service.KeyPolicy{Agent: role != "viewer" && role != "admin viewer"}
	r := mustFixtureRun(t, f)
	if role == "default owner" || role == "default other" {
		r.Origin.AssistDefault = true
		if role == "default other" {
			r.Origin.Actor = "another-pusher"
		}
		f.store.native.SeedRun(r)
	}
}

func readHeldRun(t *testing.T, f *fixture, kind, step string) {
	t.Helper()
	switch kind {
	case "get":
		call, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID})
		out, err := execute(t.Context(), call, err)
		if err != nil || len(out.Holds) != 1 {
			t.Fatal("run viewer lost hold", out, err)
		}
	case "logs":
		call, err := f.s.Service.PrepareLogs(t.Context(), workerCaller(), apicontract.LogsArgs{Repo: repository, SHA: head, Step: step})
		out, err := execute(t.Context(), call, err)
		if err != nil || out.Content != "readable log" {
			t.Fatal("commit log read lost content", out, err)
		}
	default:
		if err := readPickup(t, f, kind); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHoldLogPickupRecordsActor(t *testing.T) {
	f, h := pickupReadFixture(t)
	for generation := int64(1); generation <= 2; generation++ {
		h.Generation = generation
		f.holds.setLive(runID, []model.LiveHold{h})
		for range 2 {
			if err := readPickup(t, f, "log"); err != nil {
				t.Fatal(err)
			}
		}
		f.restart(t)
		r := mustFixtureRun(t, f)
		if len(r.Assistance.Cycles) != int(generation) || r.Assistance.Cycles[generation-1].Actor != caller().Identity {
			t.Fatal("pickup lost actor or duplicated cycle", r.Assistance)
		}
	}
}

func TestHoldLogPickupSelectsOnlyLiveHeldStep(t *testing.T) {
	for _, name := range []string{"step", "node", "other step", "other node", "aggregate", "unknown", "expired", "rerunning", "containers", "source close", "terminal run", "unassisted run", "unbound", "no holds"} {
		t.Run(name, func(t *testing.T) {
			checkHoldLogSelection(t, name)
		})
	}
}

func checkHoldLogSelection(t *testing.T, name string) {
	t.Helper()
	f, h := pickupReadFixture(t)
	q := apicontract.RunLogsArgs{ID: runID, Step: h.Step}
	selection := pickupSelection(h, name)
	switch name {
	case "unknown":
		h.AvailabilityUnknown = true
	case "expired", "rerunning":
		h.State = name
	case "containers":
		q.Containers = true
	case "source close":
		q.SourceClose = true
	case "unbound":
		h.PodUID = ""
	}
	configurePickupRun(t, f, name)
	f.holds.setLive(runID, []model.LiveHold{h})
	if name == "no holds" {
		f.holds.setLive(runID, nil)
	}
	f.logs.ReadFunc = func(context.Context, stateport.Run, apicontract.RunLogsArgs) (apicontract.LogResult, error) {
		return apicontract.LogResult{Content: "readable log", Selection: selection}, nil
	}
	pickups := 0
	holds := f.c.Holds.(ports.HoldExecFuncs)
	holds.PickupFunc = func(context.Context, stateport.Run, model.LiveHold) error { pickups++; return nil }
	f.c.Holds = holds
	f.restart(t)
	call, err := f.s.PrepareRunLogs(t.Context(), workerCaller(), q)
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	want := 0
	if name == "step" || name == "node" {
		want = 1
	}
	if pickups != want || len(mustFixtureRun(t, f).Assistance.Cycles) != want {
		t.Fatalf("pickup selection changed: pickups=%d, want %d", pickups, want)
	}
}

func pickupSelection(h model.LiveHold, name string) logcontract.Selector {
	selection := logcontract.Selector{Step: h.Step, StepSet: true}
	switch name {
	case "node":
		selection = logcontract.Selector{NodeID: h.NodeID}
	case "other step":
		selection.Step = "other"
	case "other node":
		selection.NodeID = "other"
	case "aggregate":
		selection = logcontract.Selector{}
	}
	return selection
}

func configurePickupRun(t *testing.T, f *fixture, name string) {
	t.Helper()
	switch name {
	case "terminal run", "unassisted run":
		r := mustFixtureRun(t, f)
		if name == "terminal run" {
			r.Status = stepmodel.RunFailed
		} else {
			r.Origin.AssistRequested = false
		}
		f.store.native.SeedRun(r)
	}
}
