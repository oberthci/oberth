package main

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestEventLineRendering(t *testing.T) {
	app, out, _ := fixture(t, fake.Bindings())
	page := apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{{ID: 1, Summary: "Run invented-run held; open by 2026-01-01T01:00:00Z", NextCommand: nextFixture(`run_hold_list {"id":"invented-run"}`)}}, NextAfterID: 1}}
	body, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	if err = app.render(body, false, commonOptions{resultName: "events_wait"}); err != nil {
		t.Fatal(err)
	}
	if out.String() != page.Events[0].Summary+"; next: "+eventNextText(page.Events[0].NextCommand)+"\nnext_after_id: 1\n" {
		t.Fatal("event line rendering changed", out.String())
	}
}
