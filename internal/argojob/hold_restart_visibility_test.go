package argojob_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
)

// Taken over from the #2400 review's F1 reproducer.
func TestReviewServerRestartKeepsNotReadyHold(t *testing.T) {
	f := liveResume(t)
	f.pods.Object.Status.ContainerStatuses[0].Ready = false
	e := argojob.New(f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	rows, err := e.LiveHolds(t.Context(), r)
	compositionOK(t, err)
	checkListedHold(t, rows, "")
	e = argojob.New(f.config)
	rows, err = e.LiveHolds(t.Context(), r)
	compositionOK(t, err)
	if len(rows) != 1 || !rows[0].AvailabilityUnknown {
		t.Fatalf("confirmed real hold disappeared after server restart with Ready=false: rows=%+v", rows)
	}
}

func TestSlowFirstProbeAfterRestartKeepsHold(t *testing.T) {
	for _, ready := range []bool{false, true} {
		t.Run(fmt.Sprint(ready), func(t *testing.T) {
			f := liveResume(t)
			f.pods.Object.Status.ContainerStatuses[0].Ready = ready
			e := argojob.New(f.config)
			compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
			e = argojob.New(f.config)
			started, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
			transport := f.pods.ExecFunc
			f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
				close(started)
				<-release
				return transport(ctx, q)
			}
			go func() { done <- e.ObserveHoldsForTest(t.Context(), f.request.Binding) }()
			<-started
			r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
			compositionOK(t, err)
			rows, readErr := e.LiveHolds(t.Context(), r)
			close(release)
			compositionOK(t, <-done)
			compositionOK(t, readErr)
			if len(rows) != 1 || !rows[0].AvailabilityUnknown {
				t.Fatalf("slow first probe hid hold with Ready=%t: %+v", ready, rows)
			}
		})
	}
}
