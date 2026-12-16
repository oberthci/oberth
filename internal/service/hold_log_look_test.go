package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	ports "github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
)

// A held log read starts the assist window only for the run's pusher. Any other
// identity only looks: open_by and remaining time stay as they were.
func TestHeldLogReadOpensOnlyForPusher(t *testing.T) {
	for _, role := range []string{"other agent", "other admin", "pusher", "push-only pusher"} {
		t.Run(role, func(t *testing.T) { checkHeldLogReadClock(t, role) })
	}
}

func checkHeldLogReadClock(t *testing.T, role string) {
	t.Helper()
	f, h := pickupReadFixture(t)
	h.OpenBy, h.RemainingMS = at().Add(5*time.Minute), 300000
	f.holds.setLive(runID, []model.LiveHold{h})
	c := heldLogReader(t, f, role)
	call, err := f.s.PrepareRunLogs(t.Context(), c, apicontract.RunLogsArgs{ID: runID, Step: h.Step})
	if out, err := execute(t.Context(), call, err); err != nil || out.Content != "readable log" {
		t.Fatal("held log read failed", out, err)
	}
	assertHeldLogClock(t, f, c, role)
}

func assertHeldLogClock(t *testing.T, f *fixture, c apicontract.Caller, role string) {
	t.Helper()
	openBy := at().Add(5 * time.Minute)
	list, err := f.s.PrepareRunHoldList(t.Context(), c, apicontract.RunHoldListArgs{ID: runID})
	page, err := execute(t.Context(), list, err)
	if err != nil || len(page.Holds) != 1 {
		t.Fatal("hold list failed", page, err)
	}
	got := page.Holds[0]
	if role == "pusher" || role == "push-only pusher" {
		if !got.OpenBy.IsZero() || got.RemainingMS != 1800000 {
			t.Fatalf("%s log read did not start the assist window: open_by=%v remaining_ms=%d", role, got.OpenBy, got.RemainingMS)
		}
		return
	}
	if !got.OpenBy.Equal(openBy) || got.RemainingMS != 300000 {
		t.Fatalf("%s log read changed the hold clock: open_by=%v remaining_ms=%d", role, got.OpenBy, got.RemainingMS)
	}
	if after := mustFixtureRun(t, f); len(after.Assistance.Cycles) != 0 || after.Origin.Assisted {
		t.Fatalf("%s log read recorded a pickup: %+v", role, after.Assistance)
	}
}

// heldLogReader configures the reader and a helper that swaps the notice window
// for the assist window on pickup, as the in-Pod helper does.
func heldLogReader(t *testing.T, f *fixture, role string) apicontract.Caller {
	t.Helper()
	a := caller()
	r := mustFixtureRun(t, f)
	switch role {
	case "other agent", "other admin":
		a.Admin = role == "other admin"
		r.Origin.Actor = "another-pusher"
		f.store.native.SeedRun(r)
	case "push-only pusher":
		a.Scope = []string{":push", repository}
	}
	f.store.Actors[a.Fingerprint] = a
	f.store.Policies[a.Fingerprint] = service.KeyPolicy{Agent: true}
	holds := f.c.Holds.(ports.HoldExecFuncs)
	holds.PickupFunc = func(_ context.Context, _ stateport.Run, picked model.LiveHold) error {
		// The helper replaces the unopened notice window by the assist window.
		picked.OpenBy, picked.RemainingMS = time.Time{}, 1800000
		f.holds.setLive(runID, []model.LiveHold{picked})
		return nil
	}
	f.c.Holds = holds
	f.restart(t)
	return apicontract.Caller{Actor: a}
}
