package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestLogFollowEOFBeforeRecordedStop(t *testing.T) {
	for _, middle := range []bool{false, true} {
		for i := range 200 {
			t.Run(fmt.Sprintf("middle=%t/%d", middle, i), func(t *testing.T) {
				checkLogFollowEOF(t, middle)
			})
		}
	}
}

func checkLogFollowEOF(t *testing.T, middle bool) {
	t.Helper()
	f := newRunningTailStateFixture(t)
	synctest.Test(t, func(t *testing.T) {
		defer f.reader.owner.sources.closeRun("")
		f.bindApplication(t)
		f.pods.endFollow = true
		var body strings.Builder
		for i := range 20 {
			fmt.Fprintf(&body, "line %02d\n", i)
		}
		f.pods.text = body.String()
		if middle {
			f.pods.text = "line 00\nline 01\n"
		}
		waits := 0
		f.app.config.Wait = func(ctx context.Context, _ time.Duration) error {
			<-time.After(time.Second)
			waits++
			switch waits {
			case 1: // EOF arrives while the step still appears to be running.
			case 2:
				f.pods.text = body.String()
			case 3:
				for i := range 20 {
					f.assertLine(t, fmt.Sprintf("line %02d\n", i))
				}
				f.run.Status = stepmodel.RunPassed
				f.setStatus(ctx, t, stepmodel.StepPassed)
			default:
				return context.DeadlineExceeded
			}
			return nil
		}
		if code := f.app.run(t.Context(), []string{"log", f.run.ID, "build"}); code != 0 || waits != 3 || f.diagnostic.Len() != 0 {
			t.Fatal("EOF follow did not finish cleanly", code, waits, f.out.String(), f.diagnostic.String())
		}
		for i := range 20 {
			f.assertLine(t, fmt.Sprintf("line %02d\n", i))
		}
	})
}
