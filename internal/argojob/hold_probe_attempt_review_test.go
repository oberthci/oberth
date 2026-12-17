package argojob_test

import (
	"bytes"
	"context"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"log/slog"
	"testing"
	"time"
)

func TestReviewCompletedResumeKeepsTerminationQuiet(t *testing.T) {
	for name, failure := range reviewRaceFailures() {
		t.Run(name, func(t *testing.T) {
			f, e, logs, now := probeActionFixture(t)
			recordProbeRaceAction(t, f, e, "resume")
			compositionOK(t, finishInstantDispatch(t, f, t.Context(), 0))
			f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return failure }
			for probe, gap := range []time.Duration{time.Second, time.Second, 2 * time.Second} {
				*now = now.Add(gap)
				logs.Reset()
				compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
				t.Logf("probe %d: %s", probe+1, logs.String())
				checkProbeRaceLog(t, logs.String(), "DEBUG")
			}
		})
	}
}

func TestReviewKnownRestartDoesNotReuseOldAction(t *testing.T) {
	for _, action := range []string{"release", "resume"} {
		for name, failure := range reviewRaceFailures() {
			t.Run(action+"/"+name, func(t *testing.T) {
				f, e, logs, now := probeActionFixture(t)
				recordProbeRaceAction(t, f, e, action)
				// Both native reads now agree on the new restart, not the action's attempt.
				f.pods.Object.Status.ContainerStatuses[0].RestartCount++
				f.config.Cache.(*fake.Cache).PodObjects[0] = f.pods.Object.DeepCopy()
				f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return failure }
				*now = now.Add(time.Second)
				logs.Reset()
				compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
				f.checkProbeErrorAfterEndGrace(t, e, logs, now)
			})
		}
	}
}

func TestHoldProbeConfirmedRestartDoesNotReuseOldAction(t *testing.T) {
	for _, action := range []string{"release", "resume"} {
		for name, failure := range reviewRaceFailures() {
			t.Run(action+"/"+name, func(t *testing.T) {
				f, e, logs, now := probeActionFixture(t)
				recordProbeRaceAction(t, f, e, action)
				f.pods.Object.Status.ContainerStatuses[0].RestartCount++
				f.config.Cache.(*fake.Cache).PodObjects[0] = f.pods.Object.DeepCopy()
				*now = now.Add(time.Second)
				compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
				f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return failure }
				*now = now.Add(time.Second)
				logs.Reset()
				compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
				f.checkProbeErrorAfterEndGrace(t, e, logs, now)
			})
		}
	}
}

func TestHoldProbeNewRestartOwnActionIsQuiet(t *testing.T) {
	for _, action := range []string{"release", "resume", "cancel"} {
		for name, failure := range reviewRaceFailures() {
			t.Run(action+"/"+name, func(t *testing.T) {
				f := liveResume(t)
				now := compositionClock()
				f.config.Now = func() time.Time { return now }
				f.pods.Object.Status.ContainerStatuses[0].RestartCount = 1
				f.config.Cache.(*fake.Cache).PodObjects[0] = f.pods.Object.DeepCopy()
				f.request.Hold.RestartCount = 1
				var logs bytes.Buffer
				f.config.Logger = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
				e := newTestExecutor(t, f.config)
				compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
				recordProbeRaceAction(t, f, e, action)
				if action == "resume" {
					compositionOK(t, finishInstantDispatch(t, f, t.Context(), 0))
				}
				f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return failure }
				for _, gap := range []time.Duration{time.Second, time.Second, 2 * time.Second} {
					now = now.Add(gap)
					logs.Reset()
					compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
					checkProbeRaceLog(t, logs.String(), "DEBUG")
				}
			})
		}
	}
}
