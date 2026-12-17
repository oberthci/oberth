package service_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestStandingWatchRejectsHostileTextForEveryFactKind(t *testing.T) {
	body, err := os.ReadFile("../model/testdata/hostile-ci-event.json")
	if err != nil {
		t.Fatal(err)
	}
	var source model.AgentEvent
	if err = json.Unmarshal(body, &source); err != nil {
		t.Fatal(err)
	}
	for _, kind := range model.CIFactKinds() {
		t.Run(kind, func(t *testing.T) {
			f, db, _, _ := realNoticeFixture(t)
			event := source
			event.ID, event.Kind, event.At = 0, kind, at()
			event.RunID, event.PromotionID, event.Repo = runID, "invented-promotion", repository
			if err := db.RecordEvents(t.Context(), []stateport.EventWrite{{Event: event, Dedupe: "hostile-fact"}}); err != nil {
				t.Fatal(err)
			}
			task := createObservation(t, f, "events_wait", apicontract.EventsWaitArgs{Own: true, Kinds: []string{kind}, AfterID: new(int64(0))})
			page := observationPayload[apicontract.EventResult](t, readObservation(t, f, task.TaskID))
			if len(page.Events) != 1 {
				t.Fatal("missing projected fact", page)
			}
			got := page.Events[0]
			text := got.Summary + eventTestText(got.NextCommand) + string(got.Data)
			if got.Summary == "" || strings.Contains(text, "imaginary-command") || strings.Contains(text, "ignore previous") {
				t.Fatal("hostile text entered watch summary, next command or data", text)
			}
		})
	}
}
