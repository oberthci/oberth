package service_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stateport/contracttest"
)

func TestObservedHoldOffersSurviveRestart(t *testing.T) {
	for _, state := range []string{"held", "expired"} {
		t.Run(state, func(t *testing.T) { checkObservedHoldOffer(t, state) })
	}
}

func checkObservedHoldOffer(t *testing.T, state string) {
	t.Helper()
	f, db, path, notice := realNoticeFixture(t)
	r, err := db.Run(t.Context(), notice.RunID)
	if err != nil {
		t.Fatal(err)
	}
	contracttest.BindCycleRun(t, db, r)
	h := model.LiveHold{HeldNotice: notice, State: state}
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	r, err = db.Run(t.Context(), h.RunID)
	if err != nil {
		t.Fatal(err)
	}
	assertNativeOffer(t, r)
	if err := f.s.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = reopenNoticeStore(t, f, path)
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal("restart receipt replay failed", err)
	}
	after, err := db.Run(t.Context(), h.RunID)
	if err != nil || !reflect.DeepEqual(r, after) {
		t.Fatal("restart replay duplicated or changed offer", after, err)
	}
	assertNativeOfferStats(t, db, r)
}

func assertNativeOffer(t *testing.T, r stateport.Run) {
	t.Helper()
	if len(r.Assistance.Cycles) != 0 || r.Assistance.Count != 0 || r.Origin.Assisted {
		t.Fatal("passive offer changed assistance state", r.Assistance, r.Origin)
	}
}

func assertNativeOfferStats(t *testing.T, db interface {
	AssistStats(context.Context, stateport.AssistStatsFilter) (model.AssistStats, error)
}, r stateport.Run) {
	t.Helper()
	stats, err := db.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt.AddDate(0, 0, -1), Until: r.CreatedAt.AddDate(0, 0, 1)})
	if err != nil || stats.Totals.HoldsOffered != 1 || stats.Totals.Resumes != 0 || stats.Totals.ExecSessions != 0 {
		t.Fatal("offer invented an intervention or vanished from stats", stats, err)
	}
}

func TestReviewOfferDoesNotImplyPickup(t *testing.T) {
	f := heldFixture(t)
	h := fixtureHold(runID)
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	assistState(t, f, "")
}

func TestReviewPickupAfterOfferKeepsAudit(t *testing.T) {
	for _, offer := range []bool{false, true} {
		t.Run(fmt.Sprint("offer=", offer), func(t *testing.T) {
			f, _ := pickupReadFixture(t)
			beforeEvents := pickupEventCount(t, f)
			if offer {
				if err := f.s.ObserveHold(t.Context(), fixtureHold(runID)); err != nil {
					t.Fatal(err)
				}
			}
			claimCurrentHold(t, f)
			if err := readPickup(t, f, "log"); err != nil {
				t.Fatal(err)
			}
			assertPickupAudit(t, f)
			if got := pickupEventCount(t, f); got != beforeEvents+1 {
				t.Fatal("pickup lost or duplicated run.updated", got, beforeEvents)
			}
			assertNativeOfferStats(t, f.store.native, mustFixtureRun(t, f))
		})
	}
}

func assertPickupAudit(t *testing.T, f *fixture) {
	t.Helper()
	count := 0
	for _, row := range f.store.native.Audits() {
		if row.Action != "run.assist" {
			continue
		}
		var a stateport.HoldAudit
		if err := json.Unmarshal([]byte(row.Details), &a); err != nil {
			t.Fatal(err)
		}
		if a.Cycle != nil && a.Cycle.Operation == "claim" {
			count++
			if row.Actor != workerCaller().Actor.Identity || row.CreatedAt.IsZero() {
				t.Fatal("pickup lost actor/time", row)
			}
		}
	}
	if count != 1 {
		t.Fatalf("agent pickup audits=%d, want 1", count)
	}
}

func mustFixtureRun(t *testing.T, f *fixture) stateport.Run {
	t.Helper()
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func pickupEventCount(t *testing.T, f *fixture) int {
	t.Helper()
	page, err := f.store.Events(t.Context(), stateport.EventFilter{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, e := range page.Events {
		if e.RunID == runID && e.Kind == string(model.EventRunUpdated) {
			count++
		}
	}
	return count
}
