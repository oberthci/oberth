package service_test

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestHoldStatsNoticeSplitUsesDurableDelivery(t *testing.T) {
	for _, passive := range []bool{false, true} {
		t.Run(map[bool]string{false: "agent", true: "browser"}[passive], func(t *testing.T) {
			checkDurableNoticeSplit(t, passive)
		})
	}
}

func checkDurableNoticeSplit(t *testing.T, passive bool) {
	t.Helper()
	f, db, h := observationHoldFixture(t)
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	c := holdWorker()
	c.PassiveRead = passive
	for range 2 {
		if err := f.s.RecordHoldDelivery(t.Context(), c, []model.HeldNotice{h.HeldNotice}, f.c.Now()); err != nil {
			t.Fatal(err)
		}
	}
	// Expiry keeps the hold unopened, with delivery independently recorded.
	h.State = "expired"
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	// Rebuild service projections; stats must come from the durable receipts.
	f.restart(t)
	stats, err := db.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: f.c.Now().Add(-time.Hour), Until: f.c.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	told, untold := 1, 0
	if passive {
		told, untold = 0, 1
	}
	for _, counts := range []model.AssistStatsCounts{stats.Totals, stats.Repositories[0].AssistStatsCounts} {
		if counts.HoldsNotPickedUpTold != told || counts.HoldsNotPickedUpUntold != untold || counts.HoldsNotPickedUp != 1 || counts.HoldsPickedUp != 0 {
			t.Fatal("delivery invented pickup or lost notice split", counts)
		}
	}
}
