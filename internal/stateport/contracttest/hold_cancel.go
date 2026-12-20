package contracttest

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func checkCancelOpenOffers(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	for _, mode := range []string{"untouched", "picked", "expired", "resumed"} {
		q := cycleIntent(r, "build", 1)
		q.PodUID, q.NodeID = mode, mode
		q.Kind, q.Cycle.Operation, q.Argv, q.TimeoutS = "offer", "offer", nil, 0
		r = writeCycle(t, f, "", q)
		if mode == "untouched" {
			q.Cycle.Generation = 2
			r = writeCycle(t, f, "", q)
		}
		if mode == "expired" {
			q.Cycle.Outcome = "expired"
			r = writeCycle(t, f, "", q)
		}
		if mode == "picked" || mode == "resumed" {
			q.Kind, q.Cycle.Operation = "cycle", "pickup"
			if mode == "picked" {
				q.Cycle.Operation = "claim"
				q.Participant = &model.HoldParticipant{Actor: "reader", Label: "lane", Host: "box", Session: "session-one", At: r.CreatedAt}
			}
			r = writeCycle(t, f, "reader", q)
		}
		if mode == "picked" {
			assertCancellationRefusal(t, f, r, q)
		}
		if mode == "resumed" {
			q.Revision, q.Cycle.Operation = r.Revision, "resume"
			r = writeCycle(t, f, "fixer", q)
		}
	}
	for range 2 {
		_, err := f.Port.Cancel(t.Context(), stateport.Action{Actor: "operator", Reason: "stop"}, stateport.RunCancellation{ID: r.ID, Revision: r.Revision})
		mustRun(t, err)
		r, err = f.Port.Run(t.Context(), r.ID)
		mustRun(t, err)
		assertCancelledOffers(t, f)
		assertCancelledHoldEnds(t, f, r)
	}
}

func assertCancellationRefusal(t *testing.T, f RunFixture, r stateport.Run, q stateport.HoldAction) {
	t.Helper()
	writer := f.Port.(interface {
		RefuseHold(context.Context, stateport.Action, stateport.HoldRefusal) error
	})
	refusal := stateport.HoldRefusal{RunID: r.ID, Step: q.Step, NodeID: q.NodeID, PodUID: q.PodUID, Generation: q.Cycle.Generation, NativeUID: q.Cycle.NativeUID, Reason: "hold pod changed"}
	mustRun(t, writer.RefuseHold(t.Context(), stateport.Action{Actor: "reader"}, refusal))
}

func checkSupersededOpenOffer(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	q := cycleIntent(r, "build", 1)
	q.Kind, q.Cycle.Operation, q.Argv, q.TimeoutS = "offer", "offer", nil, 0
	r = writeCycle(t, f, "", q)
	next := acceptOneRun(t, f, RunCase{ID: "new-push", Repo: r.Repo, Ref: r.Ref, Commit: strings.Repeat("b", 40)})
	_, err := f.Port.Cancel(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunCancellation{ID: r.ID, Revision: r.Revision, SupersededBy: next.ID})
	mustRun(t, err)
	statsPort := f.Port.(interface {
		AssistStats(context.Context, stateport.AssistStatsFilter) (model.AssistStats, error)
	})
	stats, err := statsPort.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: r.CreatedAt.Add(time.Hour)})
	mustRun(t, err)
	c := stats.Totals
	if c.HoldsOffered != 1 || c.HoldsNotOpened != 1 || c.SupersededWhileHeld != 1 || c.CancelledWhileHeld != 1 || len(c.NotOpenedReasons) != 1 || c.NotOpenedReasons[0] != (model.AssistReasonCount{Reason: "run superseded", Count: 1}) {
		t.Fatal("supersession missing from outcome split", c)
	}
	for _, row := range f.Audit(t) {
		if row.Action != "run.assist" {
			continue
		}
		var a stateport.HoldAudit
		mustRun(t, json.Unmarshal([]byte(row.Details), &a))
		if a.SupersededBy == next.ID && row.Actor == "operator" {
			return
		}
	}
	t.Fatal("supersession audit lost target or actor")
}

func assertCancelledOffers(t *testing.T, f RunFixture) {
	t.Helper()
	found := map[string]int{}
	for _, row := range f.Audit(t) {
		if row.Action != "run.assist" {
			continue
		}
		var a stateport.HoldAudit
		mustRun(t, json.Unmarshal([]byte(row.Details), &a))
		if a.Kind != "offer" || a.Cycle == nil || a.Cycle.Outcome != "canceled" {
			continue
		}
		found[a.PodUID]++
		if row.Actor != "operator" {
			t.Fatal("cancellation lost actor", row)
		}
		if a.PodUID == "untouched" && a.Cycle.Generation != 2 {
			t.Fatal("cancelled a historical generation", row)
		}
	}
	if len(found) != 2 || found["untouched"] != 1 || found["picked"] != 1 {
		t.Fatal("cancel snapshot included expired/resumed holds or missed open holds", found)
	}
}

func assertCancelledHoldEnds(t *testing.T, f RunFixture, r stateport.Run) {
	t.Helper()
	reader := f.Port.(interface {
		Events(context.Context, stateport.EventFilter) (model.EventPage, error)
	})
	page, err := reader.Events(t.Context(), stateport.EventFilter{RunIDs: []string{r.ID}, Kinds: []model.EventKind{model.EventRunHoldEnded}, Limit: 10, InitialHistory: true})
	mustRun(t, err)
	want := map[string]int64{"untouched": 2, "picked": 1, "resumed": 1}
	for _, event := range page.Events {
		var end model.HoldEnd
		mustRun(t, json.Unmarshal(event.Data, &end))
		if end.Outcome != "cancelled" || event.Summary != "hold cancelled" || end.Generation != want[end.PodUID] {
			t.Fatal("cancellation event did not name the exact ended hold", event, end)
		}
		if end.PodUID == "picked" {
			assertCancelledClaim(t, end)
		}
		delete(want, end.PodUID)
	}
	if len(want) != 0 {
		t.Fatal("missing cancellation events", want)
	}
}

// A run that finishes takes a dispatched resume along. A hold whose resume was
// refused, or never came, did not end here.
func checkFinishEndsResumedHold(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	for _, mode := range []string{"claimed", "refused", "uncertain", "resumed"} {
		q := cycleIntent(r, "build", 1)
		q.PodUID, q.NodeID, q.Argv, q.TimeoutS = mode, mode, nil, 0
		q.Cycle.Operation = "claim"
		r = writeCycle(t, f, "fixer", q)
		if mode == "claimed" {
			continue
		}
		q.Revision, q.Cycle.Operation = r.Revision, "resume"
		r = writeCycle(t, f, "fixer", q)
		switch mode {
		case "refused":
			q.Cycle.Operation, q.RefusalReason = "resume_refused", "hold pod changed"
		case "uncertain":
			q.Cycle.Operation, q.Cycle.Cause = "checkpoint", "dispatch_unknown"
		default:
			continue
		}
		q.Revision = r.Revision
		r = writeCycle(t, f, "fixer", q)
	}
	mustRun(t, f.Port.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunFailed}))
	page, err := f.Port.(interface {
		Events(context.Context, stateport.EventFilter) (model.EventPage, error)
	}).Events(t.Context(), stateport.EventFilter{RunIDs: []string{r.ID}, Kinds: []model.EventKind{model.EventRunHoldEnded}, Limit: 10, InitialHistory: true})
	mustRun(t, err)
	if len(page.Events) != 1 {
		t.Fatal("a finished run needs one end, for its resumed hold", page.Events)
	}
	var end model.HoldEnd
	mustRun(t, json.Unmarshal(page.Events[0].Data, &end))
	if end.PodUID != "resumed" || end.Generation != 1 || end.Outcome != stepmodel.HoldResumed {
		t.Fatal("wrong end at the run's finish", end)
	}
}

func assertCancelledClaim(t *testing.T, end model.HoldEnd) {
	t.Helper()
	if len(end.Participants) != 1 {
		t.Fatal("cancellation lost the public claim", end.Participants)
	}
	p := end.Participants[0]
	if p.Display() != "lane@box" || p.Session != "" || p.Actions["claimed"].IsZero() {
		t.Fatal("cancellation lost the public claim", p)
	}
	if end.RefusalCount != 1 || len(end.Refusals) != 1 || end.Refusals[0].Reason != "hold pod changed" {
		t.Fatal("cancellation lost the generation refusal", end.Refusals)
	}
}

func checkCancelPendingReleases(t *testing.T, f RunFixture, native bool) {
	t.Helper()
	r := assistCycleRun(t, f)
	var pending []stateport.HoldAction
	for _, tc := range []struct {
		pod                                  string
		offerBefore, offerAfter, opened, ack bool
	}{
		{pod: "claimed", offerBefore: true, opened: true},
		{pod: "unclaimed", offerBefore: true},
		{pod: "confirmed", offerBefore: true, opened: true, ack: true},
		{pod: "intent-only"},
		{pod: "intent-first", offerAfter: true},
		{pod: "confirmed-no-offer", ack: true},
	} {
		q := cycleIntent(r, "build", 1)
		q.NodeID, q.PodUID = tc.pod, tc.pod
		q.Argv, q.TimeoutS = nil, 0
		if tc.offerBefore {
			writeCancellationOffer(t, f, q)
		}
		if tc.opened {
			q.Cycle.Operation = "claim"
			writeCycle(t, f, "reader", q)
		}
		q.Cycle.Operation, q.Category = "abandon", "infra"
		r = writeCycle(t, f, "operator", q)
		if tc.offerAfter {
			r = writeCancellationOffer(t, f, q)
		}
		q.Cycle.Operation = "abandon_ack"
		if tc.ack {
			r = writeCycle(t, f, "operator", q)
		} else {
			pending = append(pending, q)
		}
	}
	repeats := 2
	if native {
		repeats = 1
	}
	for range repeats {
		var err error
		if native {
			err = f.Port.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunCancelled})
		} else {
			_, err = f.Port.Cancel(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunCancellation{ID: r.ID, Revision: r.Revision})
		}
		mustRun(t, err)
		r, err = f.Port.Run(t.Context(), r.ID)
		mustRun(t, err)
		checkPendingCancellationReceipts(t, f, r)
	}
	for _, q := range pending {
		err := moving(t, f).Assist(t.Context(), stateport.Action{Actor: "operator"}, q)
		runCode(t, err, publicerr.Conflict)
	}
	checkPendingCancellationReceipts(t, f, r)
}

func writeCancellationOffer(t *testing.T, f RunFixture, q stateport.HoldAction) stateport.Run {
	t.Helper()
	c := *q.Cycle
	q.Kind, c.Operation, q.Cycle = "offer", "offer", &c
	return writeCycle(t, f, "", q)
}

func checkPendingCancellationReceipts(t *testing.T, f RunFixture, r stateport.Run) {
	t.Helper()
	ev, err := f.Port.(interface {
		Events(context.Context, stateport.EventFilter) (model.EventPage, error)
	}).Events(t.Context(), stateport.EventFilter{RunIDs: []string{r.ID}, Kinds: []model.EventKind{model.EventRunHoldEnded}, Limit: 10, InitialHistory: true})
	mustRun(t, err)
	pods := map[string]int{}
	for _, event := range ev.Events {
		var end model.HoldEnd
		mustRun(t, json.Unmarshal(event.Data, &end))
		if end.RunID != r.ID || end.Step != "build" || end.NodeID != end.PodUID || end.Generation != 1 || end.Outcome != stepmodel.HoldCancelled {
			t.Fatal("cancellation wrote another ending", end)
		}
		pods[end.PodUID]++
	}
	if want := map[string]int{"claimed": 1, "unclaimed": 1, "intent-first": 1, "intent-only": 1}; !maps.Equal(pods, want) {
		t.Error("cancellation lost or duplicated a pending release", pods)
	}
	stats, err := f.Port.(interface {
		AssistStats(context.Context, stateport.AssistStatsFilter) (model.AssistStats, error)
	}).AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: r.CreatedAt.Add(time.Hour)})
	mustRun(t, err)
	if stats.Totals.CancelledWhileHeld != 4 || stats.Totals.ReleasedHolds != 2 || stats.Totals.HoldsOpened != 2 {
		t.Error("cancellation or release totals disagree with confirmation", stats.Totals)
	}
}
