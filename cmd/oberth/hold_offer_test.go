package main

import (
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"time"
)

func TestNativeReporterRecordsOfferWithoutReader(t *testing.T) {
	t.Parallel()
	f := newHeldStatusFixture(t)
	// Exercise production wiring, without the fixture's optional agent pickup.
	r := nativeReporter{owner: &serverOwners{service: f.svc}}
	pod := f.config.Cache.Pods(f.run.Origin.WorkflowName)[0]
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: f.run.ID, Step: f.run.Admission.Plan.Entries[0].Path, NodeID: "node", PodUID: string(pod.UID), Generation: 1, HeldSince: f.owner.c.clock.Now(), SecondsAfterOpen: 1200}, State: "held"}
	if err := r.HoldResult(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	after, err := f.config.Runs.Run(t.Context(), f.run.ID)
	if err != nil || len(after.Assistance.Cycles) != 0 || after.Assistance.Count != 0 || after.Origin.Assisted {
		t.Fatal("native reporter still depends on agent pickup", after.Assistance, err)
	}
	stats, err := f.owner.c.store.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: after.CreatedAt.Add(-time.Hour), Until: after.CreatedAt.Add(time.Hour)})
	if err != nil || stats.Totals.HoldsOffered != 1 {
		t.Fatal("native receipt missing", stats, err)
	}
}
