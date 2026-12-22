package argojob_test

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// Without an overlapping observation, pickup updates the cached opened clock
// without another probe (#2578).
func TestPickupPublishesTheOpenedClock(t *testing.T) {
	checkPickupClock(t, false, nil)
}

func TestSourceFreePatchOpensAssistWindow(t *testing.T) {
	checkPickupClock(t, true, nil)
}

func TestClaimEstimateReachesHelperPickup(t *testing.T) {
	checkPickupClock(t, false, new(int64(30)))
}

func checkPickupClock(t *testing.T, patch bool, estimate *int64) {
	t.Helper()
	f := liveResume(t)
	now := compositionClock()
	want := int64(1790000)
	if estimate != nil {
		want = *estimate * 1000
	}
	setPickupClockTransport(t, f, want, estimate)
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
		end, err := e.PickupHold(t.Context(), f.request.Binding, before, estimate)
		compositionOK(t, err)
		if !end.Equal(now.Add(time.Duration(want) * time.Millisecond)) {
			t.Fatal("pickup answer lost the helper deadline", end)
		}
	}
	after := onlyLiveHold(t, e, r)
	if after.ClockReason != "assist window" || !after.OpenBy.Equal(now.Add(time.Duration(want)*time.Millisecond)) || after.RemainingMS != want || after.OpenedMS != after.RemainingMS {
		t.Fatal("read after pickup kept the notice window", after)
	}
}

func setPickupClockTransport(t *testing.T, f *liveResumeFixture, want int64, estimate *int64) {
	t.Helper()
	now := compositionClock()
	remaining, reason := int64(300000), "notice window"
	f.pods.ExecFunc = func(_ context.Context, q argojob.ExecRequest) error {
		_, id := frameIdentity(q.Command)
		opened := int64(1800000)
		if q.Command[1] == "pickup" {
			// Opened: what an open grants is the time left, here just under the window.
			if estimate != nil && (len(q.Command) != 10 || q.Command[8] != "--expect-s" || q.Command[9] != "30") {
				t.Fatal("claim omitted the estimate from the helper request", q.Command)
			}
			remaining, reason = want, "assist window"
		}
		if reason == "assist window" {
			opened = remaining
		}
		reply := map[string]any{"t": "held", "generation": 1, "operation_id": id, "heldSince": f.request.Hold.HeldSince, "offered_at": f.request.Hold.HeldSince, "ttl": 1800, "remaining_ms": remaining, "opened_ms": opened, "open_by": now.Add(time.Duration(remaining) * time.Millisecond), "clock_reason": reason, "original_exit": 7}
		_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
		return json.NewEncoder(q.Err).Encode(reply)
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

func TestHoldExecPublishesTheOpenedClock(t *testing.T) {
	f := liveResume(t)
	now := compositionClock()
	setPickupClockTransport(t, f, 1790000, nil)
	transport := f.pods.ExecFunc
	phase := ""
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] != "exec" {
			return transport(ctx, q)
		}
		_, id := frameIdentity(q.Command)
		_, err := fmt.Fprintf(q.Err, `oberth-hold: {"t":"exit","generation":1,"operation_id":%q,"clock_reason":"assist window","open_by":%q,"remaining_ms":1790000,"opened_ms":1790000}`+"\n", id, now.Add(1790*time.Second).Format(time.RFC3339))
		phase = "exec replied"
		return err
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	before := onlyLiveHold(t, e, r)
	if before.ClockReason != "notice window" || before.OfferedAt.IsZero() {
		t.Fatal("fixture had already opened the assist window", before)
	}
	execActionableHold(t, f, e)
	after := onlyLiveHold(t, e, r)
	if phase != "exec replied" || after.ClockReason != "assist window" || !after.OpenBy.Equal(now.Add(1790*time.Second)) {
		t.Fatal("immediate list after inspection kept the old end", after)
	}
	if !after.OfferedAt.Equal(before.OfferedAt) {
		t.Fatal("inspection clock reply lost the first offer", before.OfferedAt, after.OfferedAt)
	}
}

// A pre-pickup probe can finish after the answer and replace its cached clock.
// The answer is authoritative; passive lists converge on a later observation.
func TestPickupListCanLagClaimAnswer(t *testing.T) {
	f := liveResume(t)
	setPickupClockTransport(t, f, 30000, new(int64(30)))
	transport := f.pods.ExecFunc
	captured, resume := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(resume) })
	defer unblock()
	var block atomic.Bool
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		err := transport(ctx, q)
		if q.Command[1] == "status" && block.CompareAndSwap(true, false) {
			close(captured) // The old reply is complete, but discovery has not consumed it.
			select {
			case <-resume:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return err
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	before := onlyLiveHold(t, e, r)
	block.Store(true)
	done := make(chan error, 1)
	go func() { done <- e.ObserveHoldsForTest(t.Context(), f.request.Binding) }()
	finish := sync.OnceFunc(func() {
		unblock()
		compositionOK(t, <-done)
	})
	defer finish()
	<-captured
	end, err := e.PickupHold(t.Context(), f.request.Binding, before, new(int64(30)))
	compositionOK(t, err)
	want := compositionClock().Add(30 * time.Second)
	if !end.Equal(want) || !onlyLiveHold(t, e, r).OpenBy.Equal(end) {
		t.Fatal("pickup did not return and cache its granted end", end)
	}
	finish()
	stale := onlyLiveHold(t, e, r)
	if stale.ClockReason != "notice window" || !stale.OpenBy.Equal(before.OpenBy) {
		t.Fatal("older observer did not reproduce the stale passive list", stale)
	}
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	after := onlyLiveHold(t, e, r)
	if !after.OpenBy.Equal(end) || after.ClockReason != "assist window" {
		t.Fatal("fresh observation lost the granted claim window", end, after)
	}
}
