package service_test

import (
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stateport/contracttest"
	"github.com/oberthci/oberth/internal/store"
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
	assertNativeOffer(t, r, state)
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

func assertNativeOffer(t *testing.T, r stateport.Run, state string) {
	t.Helper()
	if len(r.Assistance.Cycles) != 1 || r.Assistance.Count != 0 || r.Assistance.Cycles[0].Actor != "" {
		t.Fatal("native offer missing before any reader or action", r.Assistance)
	}
	if state == "expired" && (r.Assistance.Cycles[0].Outcome != state || r.Assistance.Cycles[0].FinishedAt == nil) {
		t.Fatal("first terminal receipt did not record expiry", r.Assistance)
	}
}

func assertNativeOfferStats(t *testing.T, db *store.Store, r stateport.Run) {
	t.Helper()
	stats, err := db.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt.AddDate(0, 0, -1), Until: r.CreatedAt.AddDate(0, 0, 1)})
	if err != nil || stats.Totals.HoldsOffered != 1 || stats.Totals.Resumes != 0 || stats.Totals.ExecSessions != 0 {
		t.Fatal("offer invented an intervention or vanished from stats", stats, err)
	}
}
