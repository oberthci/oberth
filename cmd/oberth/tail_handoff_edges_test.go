package main

import (
	"context"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"io"
	core "k8s.io/api/core/v1"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestTailCaptureBeforeFirstSourceRead(t *testing.T) {
	f := newRunningTailFixture(t)
	f.pods.text = "retained-part"
	f.captureCheckpoint(t.Context(), t, 1)
	switched := false
	f.beforeRead = func(ctx context.Context, q *apicontract.RunLogsArgs) {
		if q.SourceOffset != nil && !switched {
			switched = true
			f.pods.text += " completion\n"
			f.finish(ctx, t)
		}
	}
	f.app.config.Wait = func(context.Context, time.Duration) error { return context.DeadlineExceeded }
	code := f.app.run(t.Context(), []string{"log", f.run.ID, "build", "--tail", "--follow"})
	t.Logf("code=%d output=%q diagnostic=%q", code, f.out.String(), f.diagnostic.String())
	if !switched || code != 0 || strings.Count(f.out.String(), " completion\n") != 1 {
		t.Fatal("capture before first native page dropped retained fragment continuation")
	}
}

func TestSourceRotationDrainsBufferedLines(t *testing.T) {
	f := newRunningTailFixture(t)
	f.pods.text = "first\nsecond\n"
	q := apicontract.RunLogsArgs{ID: f.run.ID, NodeID: f.entry.NodeID, Container: f.entry.Container, SourceOffset: new(int64(0)), Limit: new(1)}
	first, err := f.reader.Read(liveLogContext(t), f.run, q)
	if err != nil || first.Content != "first\n" {
		t.Fatal(first, err)
	}
	f.captureCheckpoint(t.Context(), t, 1)
	f.pods.text = "replacement\n"
	f.captureCheckpoint(t.Context(), t, 2)
	q.SourceUID, q.SourceOffset, q.SourceGeneration = first.Meta.SourceUID, new(first.Meta.SourceOffset), new(first.Meta.FollowGeneration)
	var output strings.Builder
	output.WriteString(first.Content)
	for range 4 {
		page, err := f.reader.Read(liveLogContext(t), f.run, q)
		if err != nil {
			if publicerr.Classify(err).ID != "log_source_changed" {
				t.Fatal(err)
			}
			q.SourceOffset, q.SourceGeneration = new(int64(0)), nil
			continue
		}
		output.WriteString(page.Content)
		q.SourceOffset, q.SourceGeneration = new(page.Meta.SourceOffset), new(page.Meta.FollowGeneration)
		if !page.Meta.HasMore {
			break
		}
	}
	t.Logf("output=%q", output.String())
	if output.String() != "first\nsecond\nreplacement\n" {
		t.Fatal("rotation discarded unread bytes already buffered from the old source")
	}
}

func TestSourceEOFIdlePollKeepsPrefix(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		prefix := strings.Repeat("old\n", 20000)
		opens, reads := 0, 0
		open := func(context.Context, bool) (io.ReadCloser, error) {
			opens++
			return &countedEOFSource{Reader: strings.NewReader(prefix), count: &reads}, nil
		}
		read := testSourceRead()
		session, err := sessions.session(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		page, err := session.page(liveLogContext(t), read, open)
		if err != nil || page.Content != prefix {
			t.Fatal("setup", len(page.Content), err)
		}
		read.args.SourceUID, read.args.SourceOffset, read.args.SourceGeneration = page.Meta.SourceUID, new(page.Meta.SourceOffset), new(page.Meta.FollowGeneration)
		for poll := 2; poll <= 3; poll++ {
			<-time.After(time.Second)
			beforeOpens, beforeReads := opens, reads
			page, err = session.page(liveLogContext(t), read, open)
			if err != nil {
				t.Fatal(err)
			}
			assertEmptySourcePoll(t, page, read.args)
			t.Logf("poll=%d new_connections=%d bytes_read=%d output_bytes=%d", poll, opens-beforeOpens, reads-beforeReads, len(page.Content))
			if opens != beforeOpens+1 || reads != beforeReads+len(prefix) {
				t.Error("idle EOF must reopen once and verify its prefix")
			}
		}
	})
}

func TestSourceNativeEOFReopensOncePerPoll(t *testing.T) {
	f, pods, _ := heldLogReader(t)
	prefix := strings.Repeat("old\n", 20000)
	pods.text = prefix
	transport := &eofLogPods{heldReadPods: pods}
	f.config.Pods = transport
	f.owner.native = argojob.New(f.config)
	gets := 0
	pods.GetFunc = func() (*core.Pod, error) { gets++; return pods.Object.DeepCopy(), nil }
	reader := serverLogs{f.owner}
	synctest.Test(t, func(t *testing.T) {
		defer f.owner.sources.closeRun("")
		q := apicontract.RunLogsArgs{ID: f.run.ID, NodeID: "node", Container: "main", SourceOffset: new(int64(0))}
		first, err := reader.Read(liveLogContext(t), f.run, q)
		if err != nil || first.Content != prefix {
			t.Fatal("setup", len(first.Content), err)
		}
		q.SourceUID, q.SourceOffset, q.SourceGeneration = first.Meta.SourceUID, new(first.Meta.SourceOffset), new(first.Meta.FollowGeneration)
		for poll := 2; poll <= 3; poll++ {
			<-time.After(time.Second)
			beforeGets, beforeOpens, beforeBytes := gets, transport.opens, transport.bytes
			page, err := reader.Read(liveLogContext(t), f.run, q)
			if err != nil {
				t.Fatal(err)
			}
			assertEmptySourcePoll(t, page, q)
			t.Logf("poll=%d pod_gets=%d pod_logs=%d bytes_read=%d output_bytes=%d", poll, gets-beforeGets, transport.opens-beforeOpens, transport.bytes-beforeBytes, len(page.Content))
			if gets != beforeGets+2 || transport.opens != beforeOpens+1 || transport.bytes != beforeBytes+len(prefix) {
				t.Error("EOF poll must verify Pod ownership and reopen once")
			}
		}
	})
}

func TestTailRotationDrainsBufferedLines(t *testing.T) {
	f := newRunningTailFixture(t)
	f.pods.text = "first\nsecond\n"
	sourceReads, waits := 0, 0
	f.beforeRead = func(ctx context.Context, q *apicontract.RunLogsArgs) {
		q.Limit = new(1)
		if q.SourceOffset == nil || q.SourceClose {
			return
		}
		sourceReads++
		if sourceReads == 1 {
			f.captureCheckpoint(ctx, t, 1)
		}
		if sourceReads == 2 {
			f.pods.text = "replacement\n"
			f.captureCheckpoint(ctx, t, 2)
		}
	}
	f.app.config.Wait = func(ctx context.Context, _ time.Duration) error {
		waits++
		if waits > 1 {
			return context.DeadlineExceeded
		}
		f.finish(ctx, t)
		return nil
	}
	code := f.app.run(t.Context(), []string{"log", f.run.ID, "build", "--tail", "--follow"})
	t.Logf("code=%d source_reads=%d waits=%d output=%q diagnostic=%q", code, sourceReads, waits, f.out.String(), f.diagnostic.String())
	if code != 0 || strings.Count(f.out.String(), "first\n") != 1 || strings.Count(f.out.String(), "second\n") != 1 || strings.Count(f.out.String(), "replacement\n") != 1 {
		t.Fatal("CLI rotation lost already buffered old-source line")
	}
}

func TestSourceRotationDrainsFragmentBeforeCapturedReplacement(t *testing.T) {
	var sessions sourceSessions
	defer sessions.closeRun("")
	text := "first\nold fragment"
	open := func(context.Context, bool) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(text)), nil }
	read := testSourceRead()
	read.args.Limit = new(1)
	session, err := sessions.session(liveLogContext(t), read, open)
	if err != nil {
		t.Fatal(err)
	}
	first, err := session.page(liveLogContext(t), read, open)
	if err != nil || first.Content != "first\n" {
		t.Fatal(first, err)
	}
	read.args.SourceUID, read.args.SourceOffset, read.args.SourceGeneration = first.Meta.SourceUID, new(first.Meta.SourceOffset), new(first.Meta.FollowGeneration)
	read.entry.SourceGeneration, read.entry.State = 1, runlog.Captured
	text = "replacement\n"
	read.args.SourceGeneration = new(int64(1))
	assertSourceGenerationConflict(t, session, read, open)
	read.args.SourceGeneration = new(first.Meta.FollowGeneration)
	old, err := session.page(liveLogContext(t), read, open)
	if err != nil || old.Content != "old fragment" || !old.Meta.HasMore {
		t.Fatal("rotation lost final old-source fragment", old, err)
	}
	read.args.SourceOffset = new(old.Meta.SourceOffset)
	assertSourceGenerationConflict(t, session, read, open)
	read.args.SourceOffset, read.args.SourceGeneration = new(int64(0)), nil
	last, err := session.page(liveLogContext(t), read, open)
	if err != nil || last.Content != text || last.Meta.Follow || last.Meta.HasMore {
		t.Fatal("captured replacement did not drain from zero", last, err)
	}
}

func assertSourceGenerationConflict(t *testing.T, session *sourceSession, read sourceRead, open func(context.Context, bool) (io.ReadCloser, error)) {
	t.Helper()
	if _, err := session.page(liveLogContext(t), read, open); err == nil || publicerr.Classify(err).ID != "log_source_changed" {
		t.Fatal("source generation crossed the owned buffer", err)
	}
}

func assertEmptySourcePoll(t *testing.T, page apicontract.LogResult, q apicontract.RunLogsArgs) {
	t.Helper()
	if page.Content != "" || !page.Meta.Follow || page.Meta.HasMore || page.Meta.SourceOffset != *q.SourceOffset || page.Meta.SourceUID != q.SourceUID || page.Meta.FollowGeneration != *q.SourceGeneration {
		t.Fatal("idle EOF lost its following cursor", page)
	}
}
