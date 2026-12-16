package argojob_test

import (
	"context"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
)

func TestInterruptedStartupProbesKeepRealHoldVisible(t *testing.T) {
	f := liveResume(t)
	now := compositionClock()
	f.config.Now = func() time.Time { return now }
	e := newTestExecutor(t, f.config)
	main := &f.pods.Object.Status.ContainerStatuses[0]
	main.Ready = false
	main.State.Running.StartedAt.Time = now.Add(time.Second)
	now = now.Add(2 * time.Second)
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	transport := f.pods.ExecFunc
	calls := 0
	for i := 0; i < 4; i++ {
		ctx, cancel := context.WithCancel(t.Context())
		f.pods.ExecFunc = func(ctx context.Context, _ argojob.ExecRequest) error {
			calls++
			cancel()
			return ctx.Err()
		}
		compositionOK(t, e.DiscoverHoldForTest(ctx, t.Context(), f.request.Binding, f.request.Hold.PodUID))
		cancel()
		rows, err := e.LiveHolds(t.Context(), r)
		compositionOK(t, err)
		if len(rows) != 1 || !rows[0].AvailabilityUnknown || calls != i+1 {
			t.Errorf("real hold hidden after interrupted probe %d: calls=%d rows=%+v", i+1, calls, rows)
		}
	}
	f.pods.ExecFunc = transport
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	rows, err := e.LiveHolds(t.Context(), r)
	compositionOK(t, err)
	checkListedHold(t, rows, "")
}
