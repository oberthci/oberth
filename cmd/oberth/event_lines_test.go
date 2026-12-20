package main

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestEventLineRendering(t *testing.T) {
	app, out, _ := fixture(t, fake.Bindings())
	event := model.AgentEvent{ID: 1, Kind: string(model.EventRunHeld), Summary: "Run invented-run held", Data: json.RawMessage(`{"open_by":"2026-01-01T02:00:00+01:00"}`), NextCommand: nextFixture(`run_hold_list {"id":"invented-run"}`)}
	page := apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{event}, NextAfterID: 1}}
	body, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	if err = app.render(body, false, commonOptions{resultName: "events_wait"}); err != nil {
		t.Fatal(err)
	}
	if out.String() != event.Summary+"; open by 2026-01-01T01:00:00Z; next: "+eventNextText(event.NextCommand)+"\nnext_after_id: 1\n" {
		t.Fatal("event line rendering changed", out.String())
	}
}

// A finished event and run get name the same next command for the same run.
func TestFinishedEventLineMatchesRunGet(t *testing.T) {
	full := stepmodel.NextCall("run_logs", map[string]any{"id": "invented-run"})
	full.Before = "push_full_run"
	ask := stepmodel.NextCall("run_logs", map[string]any{"id": "invented-run"})
	ask.Before, ask.Message = "ask_operator", "Ask an operator to promote."
	patch := stepmodel.NextCall("run_patch", map[string]any{"id": "invented-run"})
	patch.Message = "Commit the patch, then push for a full run."
	for _, tc := range []struct {
		next *stepmodel.NextStep
		want string
	}{
		{stepmodel.NextCall("promote", map[string]any{"repo": "origin/team/app", "sha": "invented-sha"}), "oberth promote invented-sha"},
		{full, "git push oberth HEAD -o oberth.run=1"},
		{ask, "Ask an operator to promote."},
		{patch, "oberth run patch invented-run #commit; push -o oberth.run=1"},
	} {
		app, out, _ := fixture(t, fake.Bindings())
		event := model.AgentEvent{ID: 1, Kind: string(model.EventRunFinished), Summary: "Run invented-run finished", NextCommand: tc.next}
		page := apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{event}, NextAfterID: 1}}
		if err := app.renderEventLines(page); err != nil {
			t.Fatal(err)
		}
		if want := "Run invented-run finished; next: " + tc.want + "\nnext_after_id: 1\n"; out.String() != want || nextStepText(tc.next) != tc.want {
			t.Errorf("event line %q, want %q", out.String(), want)
		}
	}
}
