package service_test

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestHoldRecordExpiryReasonsRealStore(t *testing.T) {
	for _, reason := range []string{"notice window", "assist window", "native deadline", "4h hold cap"} {
		t.Run(reason, func(t *testing.T) { checkHoldRecordExpiryReason(t, reason) })
	}
}

func checkHoldRecordExpiryReason(t *testing.T, reason string) {
	t.Helper()
	f, db, h := observationHoldFixture(t)
	h.RemainingMS = 1200000
	f.holds.setLive(runID, []model.LiveHold{h})
	claim, err := f.s.PrepareRunHoldClaim(t.Context(), holdWorker(), apicontract.RunHoldClaimArgs{ID: runID, Step: h.Step, HoldGeneration: h.Generation})
	if _, err = execute(t.Context(), claim, err); err != nil {
		t.Fatal(err)
	}
	f.offset.Store(int64(2 * time.Minute))
	h.State, h.ClockReason, h.Actionable = "expired", reason, false
	for range 2 {
		observeHoldRecordExpiry(t, f, db, h)
	}
	assertHoldRecordExpiryEvent(t, db, reason)
	assertHoldRecordExpiryStats(t, f, db, reason)
}

func observeHoldRecordExpiry(t *testing.T, f *fixture, db *store.Store, h model.LiveHold) {
	t.Helper()
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		current, readErr := db.Run(t.Context(), runID)
		events, eventErr := db.Events(t.Context(), stateport.EventFilter{RunIDs: []string{runID}, Kinds: []model.EventKind{model.EventRunHoldEnded}, InitialHistory: true, Limit: 20})
		if readErr != nil || eventErr != nil {
			t.Fatal(readErr, eventErr)
		}
		t.Fatalf("ObserveHold(%q): %v; persisted outcome=%q cause=%q; hold-end events=%d", h.ClockReason, err, current.Assistance.Cycles[0].Outcome, current.Assistance.Cycles[0].Cause, len(events.Events))
	}
}

func assertHoldRecordExpiryEvent(t *testing.T, db *store.Store, reason string) {
	t.Helper()
	events, err := db.Events(t.Context(), stateport.EventFilter{RunIDs: []string{runID}, Kinds: []model.EventKind{model.EventRunHoldEnded}, InitialHistory: true, Limit: 20})
	if err != nil || len(events.Events) != 1 {
		t.Fatal(events, err)
	}
	var end model.HoldEnd
	if err = json.Unmarshal(events.Events[0].Data, &end); err != nil || end.Reason != reason {
		t.Fatal(end, err)
	}
	if len(end.Participants) != 1 || !end.Participants[0].Actions["claimed"].Equal(at()) {
		t.Fatal(end.Participants)
	}
}

func assertHoldRecordExpiryStats(t *testing.T, f *fixture, db *store.Store, reason string) {
	t.Helper()
	run, err := db.Run(t.Context(), runID)
	if err != nil || len(run.Assistance.Cycles) != 1 {
		t.Fatal(run.Assistance, err)
	}
	if cycle := run.Assistance.Cycles[0]; cycle.Outcome != "expired" || cycle.Cause != reason {
		t.Fatal(cycle)
	}
	stats, err := db.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: run.CreatedAt.Add(-time.Hour), Until: f.c.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	c := stats.Totals
	assertHoldRecordExpiryCounts(t, c, reason)
	if len(stats.Repositories) != 1 || !reflect.DeepEqual(stats.Repositories[0].AssistStatsCounts, c) {
		t.Fatal("repository and total differ", stats)
	}
}

func assertHoldRecordExpiryCounts(t *testing.T, c model.AssistStatsCounts, reason string) {
	t.Helper()
	if c.ExpiredHolds != 1 || c.HoldsPickedUp != 1 || c.HoldsWithExecPatchOrResume != 0 || c.HoldsOnlyOpened != 1 {
		t.Fatalf("wrong durable statistics: %+v", c)
	}
	if !reflect.DeepEqual(c.ExpiredHoldReasons, []model.AssistReasonCount{{Reason: reason, Count: 1}}) {
		t.Fatal(c.ExpiredHoldReasons)
	}
}

func TestHoldStatsClaimMarkAndDeliveryPersist(t *testing.T) {
	f, db, h := observationHoldFixture(t)
	h.RemainingMS = 1200000
	h.HeldSince = f.c.Now().Add(-time.Minute)
	f.holds.setLive(runID, []model.LiveHold{h})
	c := holdWorker()
	c.ClientName, c.Agent = "example-client", "repair"
	for _, delivery := range []string{"wait", "notice", "channel", "wait"} {
		c.HoldDelivery = delivery
		if err := f.s.RecordHoldDelivery(t.Context(), c, []model.HeldNotice{h.HeldNotice}, f.c.Now()); err != nil {
			t.Fatal(err)
		}
	}
	claim, err := f.s.PrepareRunHoldClaim(t.Context(), c, apicontract.RunHoldClaimArgs{ID: runID, Step: h.Step, HoldGeneration: h.Generation, Planted: true})
	if _, err = execute(t.Context(), claim, err); err != nil {
		t.Fatal(err)
	}
	f.offset.Store(int64(2 * time.Minute))
	assertMarkedHoldStats(t, f, c, h.HeldSince)
	counts, err := db.HoldCounts(t.Context(), runID)
	if err != nil || counts == nil || counts.Offered != 1 || counts.Opened != 1 {
		t.Fatal(counts, err)
	}
}

func assertMarkedHoldStats(t *testing.T, f *fixture, c apicontract.Caller, offered time.Time) {
	t.Helper()
	q := apicontract.RunHoldStatsArgs{ID: runID[:8], Since: f.c.Now().Add(-time.Hour).Format(time.RFC3339), Until: f.c.Now().Format(time.RFC3339)}
	call, err := f.s.PrepareRunHoldStats(t.Context(), c, q)
	got, err := execute(t.Context(), call, err)
	if err != nil || got.RunID != runID || got.Totals.WindowRunCount != 1 || got.Totals.HoldsOffered != 1 || len(got.Holds) != 1 {
		t.Fatal(got, err)
	}
	assertMarkedHoldActions(t, got.Holds[0], offered)
	q.ExcludePlanted = true
	call, err = f.s.PrepareRunHoldStats(t.Context(), c, q)
	got, err = execute(t.Context(), call, err)
	if err != nil || got.Totals.PlantedHoldsExcluded != 1 || got.Totals.HoldsOffered != 0 || got.Totals.HoldsPickedUp != 0 || len(got.Holds) != 0 {
		t.Fatal(got, err)
	}
}

func assertMarkedHoldActions(t *testing.T, h model.AssistStatsHold, offered time.Time) {
	t.Helper()
	if !h.Planted || !h.OfferedAt.Equal(offered) || h.FirstClaimAt.IsZero() || !h.FirstClaimAt.Equal(h.OpenedAt) || len(h.Actions) != 4 {
		t.Fatal(h)
	}
	deliveries := map[string]bool{}
	for _, action := range h.Actions {
		if action.ClientName != "example-client" || action.Agent != "repair" {
			t.Fatal(action)
		}
		if action.Action == "told" {
			deliveries[action.Delivery] = true
		}
	}
	if want := map[string]bool{"wait": true, "notice": true, "channel": true}; !reflect.DeepEqual(deliveries, want) {
		t.Fatal(deliveries)
	}
}
