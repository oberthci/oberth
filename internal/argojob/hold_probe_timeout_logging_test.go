package argojob

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
)

func TestHoldProbeOwnDeadlineIsNotObservationError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newAmbiguousProbe(t)
		f.e.config.Pods = &reviewProbePods{exec: func(ctx context.Context, _ ExecRequest) error {
			<-ctx.Done()
			return ctx.Err()
		}}
		f.probe(t, context.DeadlineExceeded, "DEBUG")
		memo := f.e.holdObservations[f.candidate.key]
		if !memo.hold.AvailabilityUnknown || memo.backoff == 0 {
			t.Fatal("probe deadline lost existing failure receipt or backoff", memo)
		}
	})
}

func TestHoldProbeDeadlineDoesNotHideIndependentFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newAmbiguousProbe(t)
		failure := errors.New("stream reset by peer")
		f.e.config.Pods = &reviewProbePods{exec: func(ctx context.Context, _ ExecRequest) error {
			<-ctx.Done()
			return errors.Join(ctx.Err(), failure)
		}}
		f.probe(t, failure, "ERROR")
	})
}
