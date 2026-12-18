package argojob

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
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

func TestHoldProbeOwnDeadlineGraceIsBoundedAndDoesNotSlide(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newAmbiguousProbe(t)
		f.e.config.Pods = &reviewProbePods{exec: func(ctx context.Context, _ ExecRequest) error {
			<-ctx.Done()
			return ctx.Err()
		}}
		f.probeAfter(t, context.DeadlineExceeded, "DEBUG", 0)
		failedSince := f.e.holdObservations[f.candidate.key].failedSince
		for _, delay := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second} {
			f.probeAfter(t, context.DeadlineExceeded, "DEBUG", delay)
		}
		f.probeAfter(t, context.DeadlineExceeded, "ERROR", 9*time.Second)
		f.probe(t, context.DeadlineExceeded, "ERROR")
		if got := f.e.holdObservations[f.candidate.key].failedSince; !got.Equal(failedSince) {
			t.Fatal("repeated probe timeouts moved the failure grace", failedSince, got)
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
