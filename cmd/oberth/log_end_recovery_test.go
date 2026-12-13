package main

import (
	"context"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/stepmodel"
)

//nolint:forbidigo // Measures virtual time inside synctest.
func TestSourceEOFRecoveryRateLimitsFastPolls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		read := testSourceRead()
		opens := 0
		var previous time.Time
		open := func(context.Context, bool) (io.ReadCloser, error) {
			opens++
			if opens > 1 {
				now := time.Now()
				if !previous.IsZero() && now.Sub(previous) < time.Second {
					t.Fatal("EOF reopens less than one second apart")
				}
				previous = now
			}
			return io.NopCloser(strings.NewReader("")), nil
		}
		session, err := sessions.session(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		for range 11000 {
			page, err := session.page(liveLogContext(t), read, open)
			if err != nil || !page.Meta.Follow {
				t.Fatal(page, err)
			}
			<-time.After(time.Millisecond)
		}
		if opens > 5 {
			t.Fatal("fast polling bypassed the growing reopen pause", opens)
		}
	})
}

func TestSourceEOFRecoveryResetsOnUnterminatedBytes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		read := testSourceRead()
		body := "x"
		opens := 0
		open := func(context.Context, bool) (io.ReadCloser, error) {
			opens++
			return io.NopCloser(strings.NewReader(body)), nil
		}
		session, err := sessions.session(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		for i := range 31 {
			if i > 0 && i%10 == 0 {
				body += "x"
			}
			page, err := session.page(liveLogContext(t), read, open)
			if err != nil || page.Content != "" || page.Meta.SourceOffset != 0 {
				t.Fatal("new partial bytes did not reset the recovery budget", i, page, err)
			}
			<-time.After(time.Second)
		}
		read.args.SourceStopped = true
		page, err := session.page(liveLogContext(t), read, open)
		if err != nil || page.Content != "xxxx" || page.Meta.Follow || opens > 16 {
			t.Fatal("partial progress or final fragment was lost", page, err, opens)
		}
	})
}

func TestLogFollowEOFAllowsFiveSecondStopDelay(t *testing.T) {
	f := newRunningTailStateFixture(t)
	synctest.Test(t, func(t *testing.T) {
		defer f.reader.owner.sources.closeRun("")
		f.bindApplication(t)
		f.pods.endFollow = true
		waits := 0
		f.app.config.Wait = func(ctx context.Context, _ time.Duration) error {
			<-time.After(time.Second)
			waits++
			if waits == 5 {
				f.run.Status = stepmodel.RunPassed
				f.setStatus(ctx, t, stepmodel.StepPassed)
			}
			if waits > 5 {
				return context.DeadlineExceeded
			}
			return nil
		}
		f.follow(t, &waits, 5)
		f.assertLine(t, "first live line\n")
		if f.diagnostic.Len() != 0 {
			t.Fatal(f.diagnostic.String())
		}
	})
}
