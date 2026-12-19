package service_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunNoticeContextRealStore(t *testing.T) {
	f, db, h := observationHoldFixture(t)
	if err := f.s.Held(t.Context(), h.HeldNotice); err != nil {
		t.Fatal(err)
	}
	snapshot := readOpenHoldSnapshot(t, f, apicontract.EventsWaitArgs{Own: true, Snapshot: true})
	if len(snapshot.OpenHolds) != 1 {
		t.Fatal(snapshot)
	}
	assertRunNoticeContext(t, snapshot.OpenHolds[0], h.Step)
	endHoldAction(t, f, h, "expired")
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed, Reason: "step failed"}); err != nil {
		t.Fatal(err)
	}
	r, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	page := readOpenHoldSnapshot(t, f, apicontract.EventsWaitArgs{Own: true, Snapshot: true, AfterID: new(int64(0)), Kinds: model.CIFactKinds()})
	found := map[string]bool{}
	for _, e := range page.Events {
		switch e.Kind {
		case "run.held", "run.hold_ended":
			assertRunNoticeContext(t, e, h.Step)
		case "run.finished":
			if e.Repo != r.Repo || e.Ref != r.Ref {
				t.Fatal("finished source lost", e)
			}
		default:
			continue
		}
		found[e.Kind] = true
	}
	for _, kind := range []string{"run.held", "run.hold_ended", "run.finished"} {
		if !found[kind] {
			t.Fatal("missing notice", kind)
		}
	}
}

func assertRunNoticeContext(t *testing.T, e model.AgentEvent, step string) {
	t.Helper()
	var data struct {
		Step string `json:"step"`
	}
	if err := json.Unmarshal(e.Data, &data); err != nil {
		t.Fatal(err)
	}
	if data.Step != step || e.Repo != repository || e.Ref != "refs/heads/topic" {
		t.Fatal("notice lost plan step or source", e, data)
	}
}

func TestRunNoticePlanStepSelectors(t *testing.T) {
	for _, path := range []string{"", "[2].unit", "integration-validation-for-supported-platforms.distribution-packaging-for-release-candidates.check-container-artifacts-and-runtime-contracts"} {
		t.Run(path, func(t *testing.T) { checkRunNoticePlanSelector(t, path) })
	}
}

func checkRunNoticePlanSelector(t *testing.T, path string) {
	t.Helper()
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Admission.Plan.Entries = []admissioncontract.PlanEntry{{Path: path, Name: "compile", HoldArmed: true}}
	if len(path) > 128 {
		r.Admission.Plan = admittedNoticePlan(t, r, path)
	}
	f.store.native.SeedRun(r)
	h := fixtureHold(runID)
	h.Step = path
	f.holds.setLive(runID, []model.LiveHold{h})
	snapshot := readOpenHoldSnapshot(t, f, apicontract.EventsWaitArgs{Own: true, Snapshot: true})
	if len(snapshot.OpenHolds) != 1 {
		t.Fatal(snapshot)
	}
	want := path
	if want == "" {
		want = "compile"
	}
	assertRunNoticeContext(t, snapshot.OpenHolds[0], want)
	if err := f.s.Held(t.Context(), h.HeldNotice); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(model.HoldEnd{HeldNotice: h.HeldNotice, Outcome: "expired"})
	event := model.AgentEvent{Kind: "run.hold_ended", RunID: r.ID, Repo: r.Repo, Ref: r.Ref, At: at(), Data: data}
	if err := f.c.Events.RecordEvents(t.Context(), []stateport.EventWrite{{Event: event, Dedupe: "plan-selector-end"}}); err != nil {
		t.Fatal(err)
	}
	page, err := f.s.EventsSince(t.Context(), caller(), eventsInput{Own: true, After: snapshot.NextAfterID, Kinds: []model.EventKind{model.EventRunHeld, model.EventRunHoldEnded}})
	if err != nil || len(page.Events) != 2 {
		t.Fatal(page, err)
	}
	for _, e := range page.Events {
		assertRunNoticeContext(t, e, want)
		if e.Kind == "run.hold_ended" && !strings.Contains(e.Summary, want) {
			t.Fatal("hold end summary lost selector", e.Summary)
		}
	}
}
