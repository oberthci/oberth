package service_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestRunNoticeKeepsNativeIdentifierBounds(t *testing.T) {
	for _, kind := range []string{"run.held", "run.hold_ended"} {
		t.Run(kind, func(t *testing.T) {
			checkRunNoticeNativeBound(t, kind)
		})
	}
}

func checkRunNoticeNativeBound(t *testing.T, kind string) {
	t.Helper()
	long := strings.Repeat("a", 129)
	f, db, _, _ := realNoticeFixture(t)
	data, _ := json.Marshal(model.HoldEnd{HeldNotice: model.HeldNotice{Step: "[2].unit", NodeID: long}, Outcome: "released", Category: long})
	event := model.AgentEvent{Kind: kind, RunID: runID, Repo: repository, Data: data}
	if err := db.RecordEvents(t.Context(), []stateport.EventWrite{{Event: event, Dedupe: "native-identifier-bound"}}); err != nil {
		t.Fatal(err)
	}
	page, err := f.s.EventsSince(t.Context(), caller(), eventsInput{Own: true, Kinds: []model.EventKind{model.EventKind(kind)}})
	if err != nil || len(page.Events) != 1 {
		t.Fatal(page, err)
	}
	e := page.Events[0]
	if strings.Contains(e.Summary+string(e.Data), long) {
		t.Fatal("native identifier bound changed", e)
	}
	var notice model.HeldNotice
	if err := json.Unmarshal(e.Data, &notice); err != nil || notice.Step != "[2].unit" {
		t.Fatal("plan selector lost", notice, err)
	}
	if kind == "run.held" && notice.NodeID != "unknown" || kind == "run.hold_ended" && !strings.Contains(e.Summary, "category unknown") {
		t.Fatal("native identifier fallback changed", e, notice)
	}
}
