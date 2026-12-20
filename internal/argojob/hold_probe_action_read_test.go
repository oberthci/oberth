package argojob_test

import (
	"bytes"
	"context"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stateport"
	"k8s.io/utils/clock"
)

type probeActionRuns interface{ argojob.Runs }

type slowProbeResumeRead struct {
	probeActionRuns
	read bool
}

func (r *slowProbeResumeRead) HoldEndRecorded(ctx context.Context, _ stateport.HoldEndQuery) (bool, error) {
	r.read = true
	<-ctx.Done()
	return false, ctx.Err()
}

func TestHoldProbeActionReadSharesProbeDeadline(t *testing.T) {
	f := liveResume(t)
	recordProbeRaceAction(t, f, newTestExecutor(t, f.config), "resume")
	synctest.Test(t, func(t *testing.T) {
		reader := &slowProbeResumeRead{probeActionRuns: f.config.Runs}
		f.config.Runs = reader
		var logs bytes.Buffer
		f.config.Logger = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		wall := clock.RealClock{}.Now
		f.config.Now = wall
		e := newTestExecutor(t, f.config)
		defer e.RVShutdownForTest()
		compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
		f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return reviewRaceFailures()["exit137"] }
		logs.Reset()
		started := wall()
		compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
		if elapsed := wall().Sub(started); !reader.read || elapsed != 2*time.Second {
			t.Fatal("action read extended or escaped the existing probe budget", reader.read, elapsed)
		}
		checkProbeRaceLog(t, logs.String(), "DEBUG")
		<-time.After(16 * time.Second)
		logs.Reset()
		compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
		checkProbeRaceLog(t, logs.String(), "ERROR")
	})
}
