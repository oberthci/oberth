package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestSourceTricklingReconnectLimitsReplayCost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		prefix := strings.Repeat("x\n", 1<<19)
		body, opens, bytesRead := prefix+"initial\n", 0, 0
		open := func(context.Context, bool) (io.ReadCloser, error) {
			opens++
			if opens > 1 {
				body += "x"
			}
			return &countedEOFSource{Reader: strings.NewReader(body), count: &bytesRead}, nil
		}
		read := testSourceRead()
		read.args.SourceOffset = new(int64(len(prefix)))
		session, err := sessions.session(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		var output strings.Builder
		for range 121 {
			page, err := session.page(liveLogContext(t), read, open)
			if err != nil {
				t.Fatal(err)
			}
			output.WriteString(page.Content)
			read.args.SourceOffset = new(page.Meta.SourceOffset)
			<-time.After(time.Second)
		}
		read.args.SourceStopped = true
		last, err := session.page(liveLogContext(t), read, open)
		output.WriteString(last.Content)
		if err != nil || last.Meta.Follow || output.String() != "initial\n"+strings.Repeat("x", opens-1) {
			t.Fatal("paced recovery lost or repeated bytes", output.String(), last, err)
		}
		if opens > 6 || bytesRead > 6*(len(prefix)+256) {
			t.Fatal("one new byte renewed unlimited prefix replay", opens, bytesRead)
		}
	})
}

func TestSourceLargeReplayPauseCapsAtMinute(t *testing.T) {
	for _, size := range []int64{10 << 20, 64 << 20} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var sessions sourceSessions
				defer sessions.closeRun("")
				read := testSourceRead()
				read.args.SourceOffset = new(size)
				sessions.mu.Lock()
				session, err := sessions.lookup(read)
				sessions.mu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
				session.buffer = []byte("x")
				session.paceReopen(size, false)
				opens := 0
				open := func(context.Context, bool) (io.ReadCloser, error) {
					opens++
					return io.NopCloser(strings.NewReader("")), nil
				}
				<-time.After(59 * time.Second)
				if err := session.recoverEOF(liveLogContext(t), open, false); err != nil || opens != 0 {
					t.Fatal("large replay reopened before its pace", opens, err)
				}
				<-time.After(time.Second)
				if err := session.recoverEOF(liveLogContext(t), open, false); err != nil || opens != 1 {
					t.Fatal("large replay blocked live output beyond a minute", opens, err)
				}
			})
		})
	}
}

func TestSourceHealthyProgressShortensRecoveryPause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		read := testSourceRead()
		read.args.SourceOffset = new(int64(64 << 20))
		sessions.mu.Lock()
		session, err := sessions.lookup(read)
		sessions.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		session.buffer = []byte("x")
		session.paceReopen(64<<20, false)
		<-time.After(30 * time.Second)
		session.offset += 8 << 20
		opens := 0
		open := func(context.Context, bool) (io.ReadCloser, error) {
			opens++
			return io.NopCloser(strings.NewReader("")), nil
		}
		if err := session.recoverEOF(liveLogContext(t), open, false); err != nil || opens != 0 {
			t.Fatal("healthy progress bypassed replay pacing", opens, err)
		}
		<-time.After(10 * time.Second)
		if err := session.recoverEOF(liveLogContext(t), open, false); err != nil || opens != 1 {
			t.Fatal("healthy progress left an obsolete recovery pause", opens, err)
		}
	})
}

func TestSourceQuietRecoverySurvivesSeveralHours(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		body, opens := "start\n", 0
		open := func(context.Context, bool) (io.ReadCloser, error) {
			opens++
			return &shortLogStream{Reader: strings.NewReader(body), end: io.EOF}, nil
		}
		read := testSourceRead()
		session, err := sessions.session(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		var output strings.Builder
		for second := range 4 * 60 * 60 {
			if second > 0 && second%3600 == 0 {
				body += fmt.Sprintf("hour %d\n", second/3600)
			}
			page, err := session.page(liveLogContext(t), read, open)
			if err != nil || !page.Meta.Follow || page.Meta.FollowGeneration != 0 {
				t.Fatal(second, page, err)
			}
			output.WriteString(page.Content)
			read.args.SourceOffset = new(page.Meta.SourceOffset)
			<-time.After(time.Second)
		}
		read.args.SourceStopped = true
		last, err := session.page(liveLogContext(t), read, open)
		output.WriteString(last.Content)
		if err != nil || last.Meta.Follow || output.String() != body || opens > 90 {
			t.Fatal("long quiet recovery failed or retried too often", opens, output.String(), last, err)
		}
	})
}

func TestLogFollowEOFAwaitsLateRecordedStop(t *testing.T) {
	for _, delay := range []int{20, 45} {
		t.Run(fmt.Sprint(delay), func(t *testing.T) { checkLateRecordedLogStop(t, delay) })
	}
}

func checkLateRecordedLogStop(t *testing.T, delay int) {
	t.Helper()
	f := newRunningTailStateFixture(t)
	synctest.Test(t, func(t *testing.T) {
		defer f.reader.owner.sources.closeRun("")
		f.bindApplication(t)
		f.pods.endFollow = true
		waits := 0
		f.app.config.Wait = func(ctx context.Context, _ time.Duration) error {
			<-time.After(time.Second)
			waits++
			if waits == delay {
				f.run.Status = stepmodel.RunPassed
				f.setStatus(ctx, t, stepmodel.StepPassed)
			}
			if waits > delay {
				return context.DeadlineExceeded
			}
			return nil
		}
		f.follow(t, &waits, delay)
		f.assertLine(t, "first live line\n")
		if f.diagnostic.Len() != 0 {
			t.Fatal(f.diagnostic.String())
		}
	})
}
