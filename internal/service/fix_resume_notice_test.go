package service_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestFixResumeNoticeRealStore(t *testing.T) {
	f, state, _, h := realNoticeFixture(t)
	h.HoldDeadline = at().Add(5 * time.Minute)
	if err := f.s.Held(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	first := heldEvent(t, state)
	var notice model.HeldNotice
	if err := json.Unmarshal(first.Data, &notice); err != nil {
		t.Fatal(err)
	}
	if !notice.HoldDeadline.Equal(h.HoldDeadline) {
		t.Fatal("recorded event lost context", notice)
	}
	h.HoldDeadline = h.HoldDeadline.Add(time.Hour)
	if err := f.s.Held(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	if replay := heldEvent(t, state); string(replay.Data) != string(first.Data) {
		t.Fatal("replay rescanned or changed context", replay)
	}
}

func TestFixResumeWatchContext(t *testing.T) {
	f, _, _, h := realNoticeFixture(t)
	h.HoldDeadline = at().Add(5 * time.Minute)
	task := createObservation(t, f, "events_wait", apicontract.EventsWaitArgs{Own: true, Kinds: []string{"run.held"}, TimeoutS: 10})
	if err := f.s.Held(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	out := observationPayload[apicontract.EventResult](t, readObservation(t, f, task.TaskID))
	if len(out.Events) != 1 {
		t.Fatal("watch lost held event", out)
	}
	var got model.HeldNotice
	if err := json.Unmarshal(out.Events[0].Data, &got); err != nil {
		t.Fatal(err)
	}
	if !got.HoldDeadline.Equal(h.HoldDeadline) {
		t.Fatal("watch stripped hold context", got)
	}
}
