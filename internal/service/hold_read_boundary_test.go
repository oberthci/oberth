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
		for _, role := range []string{"viewer", "admin viewer", "agent", "SSH-bound bearer", "default owner", "default other", "push-only", "other agent", "other admin"} {
			t.Run(kind+"/"+role, func(t *testing.T) {
				checkHoldReadBoundary(t, kind, role)
			})
		}
	}
}

func checkHoldReadBoundary(t *testing.T, kind, role string) {
	t.Helper()
	f, h := pickupReadFixture(t)
	c := configurePickupReader(t, f, role)
	r := mustFixtureRun(t, f)
	pickups := 0
	holds := f.c.Holds.(ports.HoldExecFuncs)
	holds.PickupFunc = func(_ context.Context, got stateport.Run, selected model.LiveHold) error {
		if got.ID != r.ID || selected.ContinuationKey() != h.ContinuationKey() {
			t.Fatal("pickup changed hold binding", got.ID, selected)
		}
		pickups++
		return nil
	}
	f.c.Holds = holds
	f.restart(t)

	readHeldRun(t, f, c, kind)
	want := boundaryPickups(kind, role)
	after := mustFixtureRun(t, f)
	if pickups != want || len(after.Assistance.Cycles) != want || after.Origin.Assisted != (want == 1) {
		t.Fatalf("pickups=%d cycles=%+v assisted=%v, want %d", pickups, after.Assistance.Cycles, after.Origin.Assisted, want)
	}
}

// Only the run's pusher opens a hold by reading its log; others only look.
func boundaryPickups(kind, role string) int {
	if kind != "log" && kind != "logs" {
		return 0
	}
	switch role {
	case "agent", "SSH-bound bearer", "default owner", "push-only":
		return 1
	}
	return 0
}

func configurePickupReader(t *testing.T, f *fixture, role string) apicontract.Caller {
	t.Helper()
	a := caller()
	a.Admin = role == "admin viewer" || role == "other admin"
	a.Scope = nil // Internal authority represents all repositories with nil scope.
	if role == "push-only" {
		a.Scope = []string{":push", repository}
	}
	switch role {
	case "viewer", "admin viewer":
		a.AuthMethod, a.Fingerprint = "bearer", "bearer:"+digestText("browser-reader")
	case "SSH-bound bearer":
		a.AuthMethod = "bearer"
	}
	f.store.Actors[a.Fingerprint] = a
	f.store.Policies[a.Fingerprint] = service.KeyPolicy{Agent: true}
	r := mustFixtureRun(t, f)
	switch role {
	case "default owner", "default other":
		r.Origin.AssistDefault = true
		if role == "default other" {
			r.Origin.Actor = "another-pusher"
		}
		f.store.native.SeedRun(r)
	case "other agent", "other admin":
		r.Origin.Actor = "another-pusher"
		f.store.native.SeedRun(r)
	}
	return apicontract.Caller{Actor: a}
}

func readHeldRun(t *testing.T, f *fixture, c apicontract.Caller, kind string) {
	t.Helper()
	step := fixtureHold(runID).Step
	switch kind {
	case "get":
		call, err := f.s.PrepareRunGet(t.Context(), c, apicontract.RunGetArgs{ID: runID})
		out, err := execute(t.Context(), call, err)
		if err != nil || len(out.Holds) != 1 {
			t.Fatal("run viewer lost hold", out, err)
		}
		return
	case "list":
		call, err := f.s.PrepareRunHoldList(t.Context(), c, apicontract.RunHoldListArgs{ID: runID})
		out, err := execute(t.Context(), call, err)
		if err != nil || len(out.Holds) != 1 {
			t.Fatal("hold viewer lost rows", out, err)
		}
		return
	}
	var call apicontract.Call[apicontract.LogResult]
	var err error
	if kind == "logs" {
		call, err = f.s.PrepareRunLogs(t.Context(), c, apicontract.RunLogsArgs{Repo: repository, SHA: head, Step: step})
	} else {
		call, err = f.s.PrepareRunLogs(t.Context(), c, apicontract.RunLogsArgs{ID: runID, Step: step})
	}
	out, err := execute(t.Context(), call, err)
	if err != nil || out.Content != "readable log" {
		t.Fatal("log read lost content", out, err)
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
