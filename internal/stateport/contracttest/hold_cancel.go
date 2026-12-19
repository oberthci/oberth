package contracttest

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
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
			r = writeCycle(t, f, "reader", q)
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
	want := map[string]int64{"untouched": 2, "picked": 1}
	for _, event := range page.Events {
		var end model.HoldEnd
		mustRun(t, json.Unmarshal(event.Data, &end))
		if end.Outcome != "cancelled" || event.Summary != "hold cancelled" || end.Generation != want[end.PodUID] {
			t.Fatal("cancellation event did not name the exact ended hold", event, end)
		}
		delete(want, end.PodUID)
	}
	if len(want) != 0 {
		t.Fatal("missing cancellation events", want)
	}
}
