package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	core "k8s.io/api/core/v1"
)

func TestRunningTailReadsRealEnd(t *testing.T) {
	for _, mode := range []string{"delayed", "chunks", "slow-chunks", "busy", "fragment", "stalled", "timeout-eof", "broken", "expired"} {
		t.Run(mode, func(t *testing.T) {
			f := newRunningTailStateFixture(t)
			synctest.Test(t, func(t *testing.T) { checkRunningTailEnd(t, f, mode) })
		})
	}
}

func checkRunningTailEnd(t *testing.T, f *runningTailFixture, mode string) {
	t.Helper()
	f.bindApplication(t)
	defer f.reader.owner.sources.closeRun("")
	var body strings.Builder
	for n := 1; n <= 100; n++ {
		fmt.Fprintf(&body, "delivery-%03d\n", n)
	}
	text := body.String()
	if mode == "fragment" {
		text = strings.TrimSuffix(text, "\n")
	}
	closes, opens := 0, 0
	f.pods.stream = func(options core.PodLogOptions) io.ReadCloser {
		opens++
		if options.Follow {
			t.Error("tail opened a following stream")
		}
		delivery := tailEndDelivery{mode: mode, text: text, follow: options.Follow, opening: opens}
		return delivery.reader(func() { closes++ })
	}
	reads := 0
	f.beforeRead = func(_ context.Context, q *apicontract.RunLogsArgs) {
		if q.SourceOffset == nil || q.SourceClose {
			return
		}
		reads++
		if mode == "expired" && reads == 2 {
			f.reader.owner.sources.remove(q.SourceUID)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	code := f.app.run(ctx, []string{"log", f.run.ID, "build", "--tail", "--limit", "3"})
	checkTailEndOutput(t, f, mode, code)
	if opens != closes {
		t.Fatal("finite source was not closed", opens, closes)
	}
	checkTailEndCleanup(t, f, mode, opens)
}

type tailEndReader struct {
	io.ReadCloser
	close func()
}

func (s *tailEndReader) Close() error {
	s.close()
	return s.ReadCloser.Close()
}

func tailEndWait(done <-chan struct{}, gap time.Duration) bool {
	timer := time.NewTimer(gap)
	defer timer.Stop()
	select {
	case <-done:
		return false
	case <-timer.C:
		return true
	}
}

func TestLogFollowersKeepSourceFollowing(t *testing.T) {
	for _, tail := range []bool{false, true} {
		t.Run(fmt.Sprint(tail), func(t *testing.T) { checkLogFollower(t, tail) })
	}
}

func checkLogFollower(t *testing.T, tail bool) {
	t.Helper()
	f := newRunningTailFixture(t)
	reads, waits := 0, 0
	f.beforeRead = func(_ context.Context, q *apicontract.RunLogsArgs) {
		if q.SourceOffset != nil {
			reads++
			if tailSnapshot(*q) {
				t.Error("follower sent a finite source mark")
			}
		}
	}
	f.app.config.Wait = func(ctx context.Context, _ time.Duration) error {
		waits++
		if !f.pods.options.Follow {
			t.Error("follower opened a finite source")
		}
		if waits > 1 {
			return context.DeadlineExceeded
		}
		f.finish(ctx, t)
		return nil
	}
	args := []string{"log", f.run.ID, "build", "--follow"}
	if tail {
		args = append(args, "--tail")
	}
	if code := f.app.run(t.Context(), args); code != 0 || waits != 1 || reads == 0 {
		t.Fatal(code, waits, reads, f.out.String(), f.diagnostic.String())
	}
}

func TestTailSourceResetKeepsFiniteRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		read := testSourceRead()
		read.args.Tail = new(true)
		opens := 0
		open := func(_ context.Context, follow bool) (io.ReadCloser, error) {
			opens++
			if follow {
				t.Error("reset lost the finite source mark")
			}
			return io.NopCloser(strings.NewReader("snapshot\n")), nil
		}
		s, err := sessions.session(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		page, err := s.page(liveLogContext(t), read, open)
		if err != nil || page.Meta.Follow || page.Meta.HasMore {
			t.Fatal(page, err)
		}
		read.args.SourceOffset, read.args.SourceGeneration = new(page.Meta.SourceOffset), new(page.Meta.FollowGeneration)
		read.entry.SourceGeneration++
		if _, err = s.page(liveLogContext(t), read, open); publicerr.Classify(err).ID != "log_source_changed" {
			t.Fatal("generation change did not reset the source", err)
		}
		read.args.SourceOffset, read.args.SourceGeneration = new(int64(0)), nil
		page, err = s.page(liveLogContext(t), read, open)
		if err != nil || page.Content != "snapshot\n" || page.Meta.Follow || page.Meta.HasMore || opens != 2 {
			t.Fatal(page, err, opens)
		}
	})
}

func checkTailEndOutput(t *testing.T, f *runningTailFixture, mode string, code int) {
	t.Helper()
	if mode == "stalled" || mode == "timeout-eof" {
		if code != 1 || !strings.Contains(f.diagnostic.String(), "Live log read timed out.") || strings.Contains(f.out.String(), "old line") || strings.Contains(f.out.String(), "unverified") {
			t.Fatal(code, f.out.String(), f.diagnostic.String())
		}
	} else if code != 0 || !strings.Contains(f.out.String(), "delivery-098\ndelivery-099\ndelivery-100\n") || strings.Contains(f.out.String(), "delivery-097") {
		t.Fatal(code, f.out.String(), f.diagnostic.String())
	}
}

type tailEndDelivery struct {
	mode, text string
	follow     bool
	opening    int
}

func (d tailEndDelivery) reader(closed func()) io.ReadCloser {
	if d.mode == "timeout-eof" {
		// This transport only returns EOF (and trailing bytes) after Close.
		return &tailEndReader{ReadCloser: &closeReleasedSource{closed: make(chan struct{})}, close: closed}
	}
	reader, writer := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer writer.Close()
		d.write(writer, done)
	}()
	return &tailEndReader{ReadCloser: reader, close: func() { closed(); close(done) }}
}

func (d tailEndDelivery) write(writer *io.PipeWriter, done <-chan struct{}) {
	switch d.mode {
	case "delayed":
		if !tailEndWait(done, 300*time.Millisecond) {
			return
		}
	case "stalled":
		_, _ = io.WriteString(writer, "old line\n")
		<-done
		return
	case "broken":
		if d.opening == 1 {
			_, _ = io.WriteString(writer, d.text[:39])
			_ = writer.CloseWithError(io.ErrUnexpectedEOF)
			return
		}
	}
	if !writeTailChunks(writer, done, d.mode, d.text) {
		return
	}
	for d.follow {
		if !tailEndWait(done, time.Millisecond) {
			return
		}
		if _, err := io.WriteString(writer, "later line\n"); err != nil {
			return
		}
	}
}

func writeTailChunks(writer io.Writer, done <-chan struct{}, mode, text string) bool {
	chunk, gap := len(text), time.Duration(0)
	switch mode {
	case "chunks", "expired":
		chunk, gap = 39, 30*time.Millisecond
	case "slow-chunks":
		chunk, gap = 39, 300*time.Millisecond
	}
	for start := 0; start < len(text); start += chunk {
		if start > 0 && !tailEndWait(done, gap) {
			return false
		}
		if _, err := io.WriteString(writer, text[start:min(start+chunk, len(text))]); err != nil {
			return false
		}
	}
	return true
}

func checkTailEndCleanup(t *testing.T, f *runningTailFixture, mode string, opens int) {
	t.Helper()
	f.reader.owner.sources.mu.Lock()
	left := len(f.reader.owner.sources.entries)
	f.reader.owner.sources.mu.Unlock()
	if left != 0 {
		t.Fatal("tail leaked a source session", left)
	}
	if (mode == "expired" || mode == "broken") && opens < 2 {
		t.Fatal("recovery was not exercised", opens)
	}
}
