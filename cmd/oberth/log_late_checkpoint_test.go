package main

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestReviewFollowerDrainsNativeAfterLateCheckpoint(t *testing.T) {
	f := newRunningTailFixture(t)
	f.pods.text = "checkpoint\nfinal native line\n"
	reservation, err := f.reader.owner.c.logs.ReserveFinal(t.Context(), f.run.ID, f.entry)
	if err != nil || reservation == nil {
		t.Fatal("reserve", reservation, err)
	}
	reads, waits := 0, 0
	f.beforeRead = func(_ context.Context, q *apicontract.RunLogsArgs) {
		if q.SourceClose {
			return
		}
		reads++
		if reads > 6 {
			t.Fatal("unexpected read loop", reads)
		}
		// A run can be cancelled while the final archive copy is pending.
		f.run.Status = stepmodel.RunCancelled
	}
	f.app.config.Wait = func(ctx context.Context, delay time.Duration) error {
		waits++
		if waits != 1 || delay != time.Second {
			t.Fatal("unexpected wait", waits, delay)
		}
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		if err := reservation.Capture(cancelled, runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader(f.pods.text)), Complete: true}); err == nil {
			t.Fatal("cancelled archive unexpectedly completed")
		}
		// A checkpoint whose source snapshot was read earlier can publish
		// after the cancelled archive releases its active reservation.
		return f.reader.owner.c.logs.Assist(ctx, f.run.ID, f.entry, runlog.AssistCapture{
			Sequence: 1, Source: io.NopCloser(strings.NewReader("checkpoint\n")), Banner: "##### Oberth assist cycle\n",
		})
	}
	code := f.app.run(t.Context(), []string{"log", f.run.ID, "build"})
	t.Logf("code=%d reads=%d waits=%d native_opens=%d native_closed=%t source_entries=%d output=%q diagnostic=%q", code, reads, waits, f.pods.Opens, f.pods.closed, len(f.reader.owner.sources.entries), f.out.String(), f.diagnostic.String())
	if code != 0 || f.diagnostic.Len() != 0 {
		t.Fatal("terminal observation during copying discarded available native output")
	}
	f.assertLine(t, "checkpoint\n")
	f.assertLine(t, "final native line\n")
	if len(f.reader.owner.sources.entries) != 0 {
		t.Fatal("follower did not close its native source")
	}
}
