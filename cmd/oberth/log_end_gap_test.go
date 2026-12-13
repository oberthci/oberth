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

func TestLogFollowLongRestartGapContinuesEveryLine(t *testing.T) {
	for _, gap := range []time.Duration{12 * time.Second, 45 * time.Second} {
		t.Run(gap.String(), func(t *testing.T) { checkLogFollowRestartGap(t, gap) })
	}
}

func checkLogFollowRestartGap(t *testing.T, gap time.Duration) {
	t.Helper()
	f := newRunningTailStateFixture(t)
	synctest.Test(t, func(t *testing.T) {
		defer f.reader.owner.sources.closeRun("")
		f.bindApplication(t)
		f.pods.endFollow = true
		f.pods.text = restartGapLines(1, 10)
		waits, next := 0, 128
		f.app.config.Wait = func(ctx context.Context, _ time.Duration) error {
			waits++
			if waits == 1 {
				f.assertLine(t, "gap line 010\n")
				f.reader.owner.sources.closeRun(f.run.ID)
				<-time.After(gap)
				f.pods.text += restartGapLines(11, 127)
				return nil
			}
			<-time.After(time.Second)
			f.assertLine(t, fmt.Sprintf("gap line %03d\n", next-1))
			if next <= 300 {
				f.pods.text += restartGapLines(next, next)
				next++
				return nil
			}
			f.run.Status = stepmodel.RunPassed
			f.setStatus(ctx, t, stepmodel.StepPassed)
			return nil
		}
		f.follow(t, &waits, 175)
		for i := 1; i <= 300; i++ {
			f.assertLine(t, fmt.Sprintf("gap line %03d\n", i))
		}
		if f.diagnostic.Len() != 0 {
			t.Fatal(f.diagnostic.String())
		}
	})
}

func restartGapLines(first, last int) string {
	var body strings.Builder
	for i := first; i <= last; i++ {
		fmt.Fprintf(&body, "gap line %03d\n", i)
	}
	return body.String()
}
