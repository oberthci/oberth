package installer

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"k8s.io/utils/clock"
)

func TestReadinessDefaultPauseAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var engine Engine
		timeline := clock.RealClock{}
		started := timeline.Now()
		if err := engine.pause(t.Context()); err != nil || timeline.Since(started) != 250*time.Millisecond {
			t.Fatal("default readiness pause changed", timeline.Since(started), err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		started = timeline.Now()
		if err := engine.pause(ctx); !errors.Is(err, context.Canceled) || timeline.Since(started) != 0 {
			t.Fatal("cancelled readiness pause did not stop immediately", timeline.Since(started), err)
		}
	})
}
