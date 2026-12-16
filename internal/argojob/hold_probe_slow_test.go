package argojob_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	"k8s.io/utils/clock"
)

func TestHoldProbeSlowHealthyExecRemainsActionable(t *testing.T) {
	f := liveResume(t)
	synctest.Test(t, func(t *testing.T) {
		wall := clock.RealClock{}.Now
		f.config.Now = wall
		transport := f.pods.ExecFunc
		var calls atomic.Int32
		durations := make(chan time.Duration, 1)
		f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
			started := wall()
			defer func() { durations <- wall().Sub(started) }()
			calls.Add(1)
			select {
			case <-time.After(1200 * time.Millisecond):
				return transport(ctx, q)
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		e := newTestExecutor(t, f.config)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- e.Run(ctx) }()
		defer func() {
			cancel()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
		}()
		<-time.After(1200 * time.Millisecond)
		synctest.Wait()
		if elapsed := <-durations; elapsed != 1200*time.Millisecond {
			t.Errorf("healthy exec was cut short: %s", elapsed)
		}
		r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
		compositionOK(t, err)
		for range 3 {
			rows, err := e.LiveHolds(t.Context(), r)
			compositionOK(t, err)
			h := checkListedHold(t, rows, "")
			if h.State != "held" {
				t.Fatal("slow healthy exec did not read held", h)
			}
		}
		if calls.Load() != 1 {
			t.Fatal("cached reads executed additional probes", calls.Load())
		}
	})
}
