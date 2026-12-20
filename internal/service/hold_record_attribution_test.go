package service_test

import (
	"encoding/json"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"testing"
)

func TestRVStandaloneWaitLabelsReachHoldEnd(t *testing.T) {
	f, db, h := observationHoldFixture(t)
	c := holdWorker()
	c.LeaseSession = ""
	for _, label := range []string{"reader-one", "reader-two"} {
		c.Agent = label
		if err := f.s.RecordHoldDelivery(t.Context(), c, []model.HeldNotice{h.HeldNotice}, f.c.Now()); err != nil {
			t.Fatal(err)
		}
	}
	h.State = "expired"
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	page, err := db.Events(t.Context(), stateport.EventFilter{RunIDs: []string{runID}, Kinds: []model.EventKind{model.EventRunHoldEnded}, InitialHistory: true, Limit: 20})
	if err != nil || len(page.Events) != 1 {
		t.Fatal(page, err)
	}
	var end model.HoldEnd
	if err = json.Unmarshal(page.Events[0].Data, &end); err != nil {
		t.Fatal(err)
	}
	labels := map[string]bool{}
	for _, p := range end.Participants {
		labels[p.Label] = true
	}
	if !labels["reader-one"] || !labels["reader-two"] {
		t.Fatalf("standalone wait delivery lost an agent label: got %v; want both reader-one and reader-two", labels)
	}
}

func TestRVKnownHoldCommitRefusalKeepsBinding(t *testing.T) {
	f, db, h := observationHoldFixture(t)
	c := holdWorker()
	call, err := f.s.PrepareRunResume(t.Context(), c, apicontract.RunResumeArgs{ID: runID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation, Commit: "1111111111111111111111111111111111111111", Patch: "fixture"})
	if _, err = execute(t.Context(), call, err); err == nil {
		t.Fatal("expected live commit refusal")
	}
	listing, err := f.s.PrepareRunHoldList(t.Context(), c, apicontract.RunHoldListArgs{ID: runID})
	got, err := execute(t.Context(), listing, err)
	if err != nil || len(got.Holds) != 1 {
		t.Fatal(got, err)
	}
	r, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	stats, err := db.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt.AddDate(0, 0, -1), Until: r.CreatedAt.AddDate(0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	if len(stats.Totals.Refusals) != 1 || stats.Totals.Refusals[0].Reason != "commit excludes patch and from_step" {
		t.Fatal("refusal was not counted", stats.Totals.Refusals)
	}
	if len(got.Holds[0].Refusals) != 1 {
		t.Fatalf("refusal counted in stats but absent from exact selected hold: %v", got.Holds[0].Refusals)
	}
}
