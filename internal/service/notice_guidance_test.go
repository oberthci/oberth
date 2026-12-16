package service_test

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNoticeJournalGuidanceAndWait(t *testing.T) {
	f, db, _, original := realNoticeFixture(t)
	for i, step := range []string{"build", "other", "build", "build"} {
		h := original
		h.Step, h.PodUID = step, fmt.Sprintf("pod-%d", i)
		h.HeldSince = original.HeldSince.Add(time.Duration(i) * time.Second)
		h.OpenBy, h.SecondsAfterOpen = h.HeldSince.Add(300*time.Second), 1800
		h.PatchOnly = i == 3
		if err := f.s.Held(t.Context(), h); err != nil {
			t.Fatal(err)
		}
		if err := f.s.Held(t.Context(), h); err != nil {
			t.Fatal("duplicate", err)
		}
	}
	page, err := db.Events(t.Context(), stateport.EventFilter{RunIDs: []string{runID}, Kinds: []model.EventKind{model.EventRunHeld}, Limit: 100, InitialHistory: true})
	if err != nil || len(page.Events) != 4 {
		t.Fatal(page, err)
	}
	for i, e := range page.Events {
		checkNoticeEvent(t, e, i)
	}
	replay := original
	replay.PodUID = "pod-0"
	replay.OpenBy = replay.HeldSince.Add(30 * time.Minute)
	if err = f.s.Held(t.Context(), replay); err != nil {
		t.Fatal("pickup/restart changed immutable notice", err)
	}
	if err = f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed, NativePhase: new(stepmodel.NativeFailed), Reason: "step failed"}); err != nil {
		t.Fatal(err)
	}
	task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, task.TaskID))
	if len(out.HeldNotices) != 4 || out.HeldNotices[3].Guidance != "Find the cause, or release and fix in a commit." || !out.HeldNotices[3].PatchOnly {
		t.Fatal("wait lost recorded guidance", out)
	}
}

func checkNoticeEvent(t *testing.T, e model.AgentEvent, i int) {
	t.Helper()

	var h model.HeldNotice
	if err := json.Unmarshal(e.Data, &h); err != nil {
		t.Fatal(err)
	}
	if !h.OpenBy.Equal(h.HeldSince.Add(300*time.Second)) || h.SecondsAfterOpen != 1800 || nextTestText(h.FirstCommand) != "oberth log "+runID+" "+h.Step {
		t.Fatal("notice lost times or first command", h)
	}
	want := ""
	if i == 3 {
		want = "Find the cause, or release and fix in a commit."
	}
	if h.Guidance != want || h.PatchOnly != (i == 3) {
		t.Fatal("guidance did not count same-step holds once across Pods", i, h)
	}
	var wire map[string]any
	if err := json.Unmarshal(e.Data, &wire); err != nil {
		t.Fatal(err)
	}
	if _, ok := wire["ttl_seconds"]; ok {
		t.Fatal("removed field survived", wire)
	}
}
