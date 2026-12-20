package service_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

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
	holds.PickupFunc = func(_ context.Context, got stateport.Run, selected model.LiveHold, _ *int64) (time.Time, error) {
		if got.ID != r.ID || selected.ContinuationKey() != h.ContinuationKey() {
			t.Fatal("pickup changed hold binding", got.ID, selected)
		}
		pickups++
		return time.Time{}, nil
	}
	f.c.Holds = holds
	f.restart(t)

	readHeldRun(t, f, c, kind)
	after := mustFixtureRun(t, f)
	if pickups != 0 || len(after.Assistance.Cycles) != 0 || after.Origin.Assisted {
		t.Fatalf("read opened a hold: pickups=%d cycles=%+v", pickups, after.Assistance.Cycles)
	}
	want := 0
	if kind == "log" || kind == "logs" {
		switch role {
		case "agent", "SSH-bound bearer", "default owner", "push-only":
			want = 1
		}
	}
	if got := holdLogLookCount(t, f, h); got != want {
		t.Fatalf("look receipts=%d, want %d", got, want)
	}
}

func holdLogLookCount(t *testing.T, f *fixture, h model.LiveHold) int {
	t.Helper()
	n := 0
	for _, row := range f.store.native.Audits() {
		if row.ResourceID != h.RunID || row.Action != "run.assist" {
			continue
		}
		var receipt stateport.HoldAudit
		if err := json.Unmarshal([]byte(row.Details), &receipt); err != nil {
			t.Fatal(err)
		}
		if receipt.Cycle != nil && receipt.Cycle.Operation == "looked" && receipt.Cycle.Generation == h.Generation && receipt.NodeID == h.NodeID {
			if row.Actor != caller().Identity || receipt.Participant == nil || receipt.Participant.Actor != caller().Identity {
				t.Fatal("look receipt lost its reader", row)
			}
			n++
		}
	}
	return n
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
		if n := holdLogLookCount(t, f, h); n != 1 {
			t.Fatal("read lost or duplicated the look receipt", n)
		}
		assertNativeOffer(t, mustFixtureRun(t, f))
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
	holds.PickupFunc = func(context.Context, stateport.Run, model.LiveHold, *int64) (time.Time, error) {
		pickups++
		return time.Time{}, nil
	}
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
	if got := holdLogLookCount(t, f, h); pickups != 0 || got != want {
		t.Fatalf("look selection changed: pickups=%d receipts=%d, want %d receipts", pickups, got, want)
	}
	assertNativeOffer(t, mustFixtureRun(t, f))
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
