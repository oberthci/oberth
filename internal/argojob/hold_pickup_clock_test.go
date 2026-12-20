package argojob_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// A read right after a pickup tells the opened clock, not the notice window the
// last probe saw (#2578).
func TestPickupPublishesTheOpenedClock(t *testing.T) {
	checkPickupClock(t, false)
}

func TestSourceFreePatchOpensAssistWindow(t *testing.T) {
	checkPickupClock(t, true)
}

func checkPickupClock(t *testing.T, patch bool) {
	t.Helper()
	f := liveResume(t)
	now := compositionClock()
	remaining, reason := int64(300000), "notice window"
	f.pods.ExecFunc = func(_ context.Context, q argojob.ExecRequest) error {
		_, id := frameIdentity(q.Command)
		opened := int64(1800000)
		if q.Command[1] == "pickup" {
			// Opened: what an open grants is the time left, here just under the window.
			remaining, reason = 1790000, "assist window"
		}
		if reason == "assist window" {
			opened = remaining
		}
		reply := map[string]any{"t": "held", "generation": 1, "operation_id": id, "heldSince": f.request.Hold.HeldSince, "ttl": 1800, "remaining_ms": remaining, "opened_ms": opened, "open_by": now.Add(time.Duration(remaining) * time.Millisecond), "clock_reason": reason, "original_exit": 7}
		_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
		return json.NewEncoder(q.Err).Encode(reply)
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	before := onlyLiveHold(t, e, r)
	if before.ClockReason != "notice window" || !before.OpenBy.Equal(now.Add(5*time.Minute)) || before.OpenedMS != 1800000 {
		t.Fatal("probe lost the unopened clock", before)
	}
	if patch {
		_, err = e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{})
		compositionOK(t, err)
	} else {
		compositionOK(t, e.PickupHold(t.Context(), f.request.Binding, before))
	}
	after := onlyLiveHold(t, e, r)
	if after.ClockReason != "assist window" || !after.OpenBy.Equal(now.Add(1790*time.Second)) || after.RemainingMS != 1790000 || after.OpenedMS != after.RemainingMS {
		t.Fatal("read after pickup kept the notice window", after)
	}
}

func onlyLiveHold(t *testing.T, e *argojob.Executor, r stateport.Run) model.LiveHold {
	t.Helper()
	rows, err := e.LiveHolds(t.Context(), r)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	return rows[0]
}
