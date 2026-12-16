package argojob_test

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
)

func TestHoldProbeCancellationWithoutGeneration(t *testing.T) {
	for _, receipt := range []string{"first_probe", "observer_restart"} {
		for name, failure := range reviewRaceFailures() {
			t.Run(receipt+"/"+name, func(t *testing.T) {
				f := liveResume(t)
				var logs bytes.Buffer
				f.config.Logger = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
				e := newTestExecutor(t, f.config)
				if receipt == "observer_restart" {
					compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
				}
				recordProbeRaceAction(t, f, e, "cancel")
				if receipt == "observer_restart" {
					e = newTestExecutor(t, f.config)
				}
				f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return failure }
				logs.Reset()
				compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
				checkProbeRaceLog(t, logs.String(), "DEBUG")
			})
		}
	}
}
