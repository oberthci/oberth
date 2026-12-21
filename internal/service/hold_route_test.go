package service_test

import (
	"encoding/json"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"testing"
	"time"
)

func TestHoldRouteAcrossListNoticeAndWait(t *testing.T) {
	for _, only := range []bool{false, true} {
		f := heldFixture(t)
		h := fixtureHold(runID)
		h.PatchOnly = only
		h.Generation = 2
		f.holds.setLive(runID, []model.LiveHold{h})
		if err := f.s.Held(t.Context(), h.HeldNotice); err != nil {
			t.Fatal(err)
		}
		call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
		if err != nil {
			t.Fatal(err)
		}
		page, err := call(t.Context())
		if err != nil || len(page.Holds) != 1 {
			t.Fatal(page, err)
		}
		requireRoute(t, page.Holds[0], only)
		wait, err := f.s.RunWait(t.Context(), workerCaller().Actor, viewQuery{ID: runID, Until: "held"}, time.Second)
		if err != nil || len(wait.HeldNotices) != 1 {
			t.Fatal(wait, err)
		}
		requireRoute(t, wait.HeldNotices[0], only)
		requireRecordedRoute(t, f, only)
	}
}

func requireRoute(t *testing.T, value any, only bool) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Route string `json:"repair_route"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	want := "exec, then resume; edits under .oberth/ cannot be resumed"
	if only {
		want = "patch-only: resume with a patch; edits under .oberth/ cannot be resumed"
	}
	if wire.Route != want || len(wire.Route) > 80 {
		t.Fatalf("route=%q want %q", wire.Route, want)
	}
}

func TestAuthorCommitFailureAdvice(t *testing.T) {
	f := setup(t)
	r := seedResumeAdvice(f)
	r.Admission.Plan.Entries[0].Path = "test"
	r.Admission.Plan.Entries[0].HoldArmed = false
	r.Admission.Plan.Entries[0].HoldRefusal = "author: needs a commit"
	r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor, Step: "test"}
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "test", Status: stepmodel.StepFailed}})
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil || got.Advisory != "No hold recorded. Commit the fix and push with -o oberth.run=1." {
		t.Fatalf("advice=%q err=%v", got.Advisory, err)
	}
	requireNextAdvice(t, got.RunSummary, "git push oberth HEAD -o oberth.run=1 # fix and commit first")
}

func TestOwnedEventsRepairRoute(t *testing.T) {
	for _, only := range []bool{false, true} {
		f, _, _, h := realNoticeFixture(t)
		task := createObservation(t, f, "events_wait", apicontract.EventsWaitArgs{Own: true, Kinds: model.CIFactKinds()})
		h.PatchOnly = only
		if err := f.s.Held(t.Context(), h); err != nil {
			t.Fatal(err)
		}
		page := observationPayload[apicontract.EventResult](t, readObservation(t, f, task.TaskID))
		if len(page.Events) != 1 {
			t.Fatal(page)
		}
		requireRoute(t, page.Events[0].Data, only)
	}
}

func requireRecordedRoute(t *testing.T, f *fixture, only bool) {
	t.Helper()
	events, err := f.store.Events(t.Context(), stateport.EventFilter{RunIDs: []string{runID}, Kinds: []model.EventKind{model.EventRunHeld}, Limit: 20, InitialHistory: true})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range events.Events {
		var notice model.HeldNotice
		if err := json.Unmarshal(e.Data, &notice); err != nil {
			t.Fatal(err)
		}
		if notice.Generation == 2 {
			requireRoute(t, notice, only)
			found = true
		}
	}
	if !found {
		t.Fatal("notice missing")
	}
}
