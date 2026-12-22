package argojob

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/model"
	kexec "k8s.io/client-go/util/exec"
	"k8s.io/utils/clock"
)

func TestHoldProbeSuccessfulResultAtBatchDeadlineIsApplied(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wall := clock.RealClock{}.Now
		pods := &reviewProbePods{exec: func(ctx context.Context, q ExecRequest) error {
			<-ctx.Done()
			_, err := fmt.Fprintf(q.Err, "oberth-hold: {\"t\":\"held\",\"generation\":9,\"heldSince\":%[1]q,\"offered_at\":%[1]q,\"ttl\":1200,\"remaining_ms\":60000}\n", wall().Format(time.RFC3339))
			return err
		}}
		e := reviewProbeExecutor(t, pods, wall)
		p := reviewProbe(0, true)
		ctx, cancel := context.WithTimeout(t.Context(), 350*time.Millisecond)
		defer cancel()
		holds := make([]model.LiveHold, 1)
		start := wall()
		e.probeHolds(ctx, holds, []holdProbe{p})
		if elapsed := wall().Sub(start); elapsed != 350*time.Millisecond {
			t.Fatal("exec did not complete at the batch deadline", elapsed)
		}
		memo := e.holdObservations[p.key]
		for _, h := range []model.LiveHold{holds[0], memo.hold} {
			if h.State != "held" || h.Generation != 9 || h.AvailabilityUnknown {
				t.Error("successful result was discarded at the batch deadline", h)
			}
		}
		if memo.backoff != 0 || !memo.probed.Equal(wall()) {
			t.Error("completed result was treated as a deferred attempt", memo)
		}
	})
}

func TestHoldProbeRunningExecFinishesAfterBatchCutoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wall := clock.RealClock{}.Now
		start := wall()
		var active, calls atomic.Int32
		pods := &reviewProbePods{exec: func(ctx context.Context, q ExecRequest) error {
			if n := active.Add(1); n > 4 {
				t.Errorf("unbounded status concurrency: %d", n)
			}
			defer active.Add(-1)
			calls.Add(1)
			if elapsed := wall().Sub(start); elapsed >= 2*time.Second {
				t.Errorf("probe started after batch cutoff: %s", elapsed)
			}
			return batchDrainHoldStatus(ctx, q)
		}}
		e := reviewProbeExecutor(t, pods, wall)
		probes := make([]holdProbe, 9)
		for i := range probes {
			probes[i] = reviewProbe(i, true)
		}
		holds := make([]model.LiveHold, len(probes))
		e.probeHolds(t.Context(), holds, probes)
		if elapsed := wall().Sub(start); elapsed != 3500*time.Millisecond {
			t.Errorf("running probes did not get their own 2s limit within the 4s batch bound: %s", elapsed)
		}
		if calls.Load() != 8 || active.Load() != 0 {
			t.Error("batch did not stop starting probes and join running workers", calls.Load(), active.Load())
		}
		checkBatchDrainReceipts(t, e, holds, probes)
	})
}

func checkBatchDrainReceipts(t *testing.T, e *Executor, holds []model.LiveHold, probes []holdProbe) {
	t.Helper()
	for i := 4; i < 8; i++ {
		memo := e.holdObservations[probes[i].key]
		if !holds[i].AvailabilityUnknown || memo.backoff != time.Second || !memo.probed.Equal(e.config.Now()) {
			t.Error("late probe timeout was not applied as a pod failure", i, holds[i], memo)
		}
	}
	memo := e.holdObservations[probes[8].key]
	if !memo.attempted.IsZero() || !memo.probed.IsZero() || memo.backoff != 0 || !memo.next.IsZero() || memo.active {
		t.Error("skipped probe acquired failure or attempt state")
	}
	if !memo.hold.AvailabilityUnknown {
		t.Error("skipped probe lost its unknown visibility")
	}
}

func batchDrainHoldStatus(ctx context.Context, q ExecRequest) error {
	switch q.Pod {
	case "pod-0", "pod-1", "pod-2", "pod-3":
		select {
		case <-time.After(1500 * time.Millisecond):
			return kexec.CodeExitError{Code: 122}
		case <-ctx.Done():
			return ctx.Err()
		}
	default:
		<-ctx.Done()
		return ctx.Err()
	}
}
