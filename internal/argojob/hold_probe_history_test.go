package argojob

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestHoldProbeAmbiguousEndPreservesCompletedHistory(t *testing.T) {
	for i, failure := range ambiguousProbeErrors() {
		for _, history := range []struct{ cutoff, failed bool }{
			{}, {cutoff: true}, {failed: true}, {cutoff: true, failed: true},
		} {
			t.Run(fmt.Sprintf("error-%d/cutoff-%t/previous-failure-%t", i, history.cutoff, history.failed), func(t *testing.T) {
				f := newAmbiguousProbe(t)
				if history.failed {
					f.probe(t, failure, "DEBUG")
				}
				before := f.e.holdObservations[f.candidate.key]
				interruptAmbiguousProbe(t, f, history.cutoff)
				after := f.e.holdObservations[f.candidate.key]
				if !after.probed.Equal(before.probed) || !after.failedSince.Equal(before.failedSince) || history.failed && !errors.Is(after.probeError, before.probeError) {
					t.Fatal("interrupted probe changed completed history", before, after)
				}
				want := "DEBUG"
				if history.failed {
					want = "ERROR"
				}
				f.probe(t, failure, want)
				f.probe(t, failure, "ERROR")
			})
		}
	}
}

func interruptAmbiguousProbe(t *testing.T, f *ambiguousProbeFixture, cutoff bool) {
	t.Helper()
	f.clock.Step(holdDiscoveryInterval)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if !cutoff {
		cancel()
		f.e.discoverHold(t.Context(), ctx, f.candidate.observation, f.candidate.key)
		return
	}
	pods := f.e.config.Pods
	f.e.config.Pods = &reviewProbePods{exec: func(context.Context, ExecRequest) error {
		cancel()
		return context.Canceled
	}}
	f.e.discoverHold(ctx, t.Context(), f.candidate.observation, f.candidate.key)
	f.e.config.Pods = pods
}
