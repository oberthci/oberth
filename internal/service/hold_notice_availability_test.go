package service_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// A hold the server will refuse to repair arrives with actionable:false and a
// fixed reason in run_wait and in both events_wait projections, so an agent can
// skip or release it without opening it.
func TestBlockedHoldNoticeCarriesFixedReason(t *testing.T) {
	for _, reason := range []string{model.HoldSecretStepReason, model.HoldDeadlineReason} {
		t.Run(reason, func(t *testing.T) { checkBlockedHoldNotice(t, reason) })
	}
}

func checkBlockedHoldNotice(t *testing.T, reason string) {
	t.Helper()
	f := heldFixture(t)
	h := fixtureHold(runID)
	h.NodeID, h.PodUID, h.Generation, h.HeldSince = "blocked-node", "blocked-pod", 2, at().Add(time.Minute)
	h.Actionable, h.Reason, h.Detail = false, reason, "Authored words never enter a notice."
	f.holds.setLive(runID, []model.LiveHold{h})
	f.store.native.SeedNodes(runID, []stateport.Node{{NodeID: h.NodeID, PodUID: h.PodUID, Path: h.Step, PodName: h.PodName, Status: stepmodel.StepRunning}})

	result, err := f.s.Wait(t.Context(), caller(), viewQuery{ID: runID, Until: "held"}, time.Second)
	if err != nil || len(result.HeldNotices) != 1 {
		t.Fatal("run_wait lost the blocked hold", result, err)
	}
	assertBlockedNotice(t, "run_wait", result.HeldNotices[0], reason)

	if err := f.s.Held(t.Context(), h.Notice()); err != nil {
		t.Fatal(err)
	}
	for _, own := range []bool{false, true} {
		page, err := f.s.EventsWait(t.Context(), caller(), eventsInput{Kinds: []model.EventKind{model.EventRunHeld}, RunIDs: []string{runID}, Own: own, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, e := range page.Events {
			var notice model.HeldNotice
			if err := json.Unmarshal(e.Data, &notice); err != nil || notice.NodeID != h.NodeID {
				continue
			}
			found = true
			assertBlockedNotice(t, "events_wait", notice, reason)
			if own && !strings.HasSuffix(e.Summary, "; not actionable: "+reason) {
				t.Fatalf("own watch summary hides the block: %q", e.Summary)
			}
		}
		if !found {
			t.Fatalf("events_wait own=%v lost the blocked hold: %+v", own, page.Events)
		}
	}
}

func assertBlockedNotice(t *testing.T, where string, n model.HeldNotice, reason string) {
	t.Helper()
	raw, _ := json.Marshal(n)
	if n.Actionable || n.Reason != reason || !n.Blocked() || !strings.Contains(string(raw), `"actionable":false`) || !strings.Contains(string(raw), `"reason":"`+reason+`"`) || strings.Contains(string(raw), "Authored") {
		t.Fatalf("%s notice lacks the fixed block: %s", where, raw)
	}
}
