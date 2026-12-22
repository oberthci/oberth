package argojob_test

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	clockfake "k8s.io/utils/clock/testing"
)

func TestHoldAvailabilityLogsReasonChangesWithoutCountdownSpam(t *testing.T) {
	f := nativeDeadlineResume(t)
	clock := clockfake.NewFakeClock(compositionClock())
	f.config.Now = clock.Now
	var logs bytes.Buffer
	f.config.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	for tick, want := range []struct {
		advance        time.Duration
		remaining      int64
		reason, detail string
		lines          int
	}{
		{0, 10000, "", "", 1},
		{8100 * time.Millisecond, 1900, "native deadline too soon", "Only 2 s remain before the native deadline;", 2},
		{time.Second, 900, "native deadline too soon", "Only 1 s remain before the native deadline;", 2},
		{time.Second, 0, "hold expired", "native or hold deadline elapsed", 3},
	} {
		clock.Step(want.advance)
		e.ProcessForTest(t.Context(), f.request.Binding.Workflow.Name)
		r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
		compositionOK(t, err)
		holds, err := e.LiveHolds(t.Context(), r)
		compositionOK(t, err)
		h := checkListedHold(t, holds, want.reason)
		if h.RemainingMS != want.remaining || !strings.Contains(h.Detail, want.detail) {
			t.Fatal("countdown or public detail changed", tick, h)
		}
		if got := strings.Count(logs.String(), `"msg":"hold availability"`); got != want.lines {
			t.Fatalf("tick %d: want %d availability logs, got %d: %s", tick, want.lines, got, logs.String())
		}
		if strings.Contains(logs.String(), "offer_error") {
			t.Fatal("availability without an offer failure logged an offer error", logs.String())
		}
	}
}
