package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestRecordedRotationRejectsUnverifiedPendingBytes(t *testing.T) {
	for _, generations := range [][2]int64{{1, 1}, {2, 2}, {1, 2}} {
		t.Run(fmt.Sprint(generations), func(t *testing.T) { checkRecordedRotationPrefix(t, generations) })
	}
}

func checkRecordedRotationPrefix(t *testing.T, generations [2]int64) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		read := testSourceRead()
		prefix := "verified\n"
		read.entry.SourceBytes = int64(len(prefix))
		read.entry.SourceSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(prefix)))
		read.args.SourceOffset = new(int64(len(prefix)))
		source := &closeReleasedSource{closed: make(chan struct{})}
		opens := 0
		open := func(context.Context, bool) (io.ReadCloser, error) {
			opens++
			if opens == 1 {
				return source, nil
			}
			return io.NopCloser(strings.NewReader("replacement\n")), nil
		}
		session, err := sessions.session(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		first, err := session.page(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(first, err)
		}
		read.args.SourceUID, read.args.SourceOffset, read.args.SourceGeneration = first.Meta.SourceUID, new(first.Meta.SourceOffset), new(first.Meta.FollowGeneration)
		read.entry.SourceGeneration = generations[0]
		page, err := session.page(liveLogContext(t), read, open)
		for range 60 {
			if err != nil {
				break
			}
			page, err = session.page(liveLogContext(t), read, open)
		}
		if err == nil || publicerr.Classify(err).ID != "log_source_changed" || page.Content != "" {
			t.Fatal("rotation emitted an unverified pending prefix", page.Content, err)
		}
		read.args.SourceOffset, read.args.SourceGeneration = new(int64(0)), nil
		read.entry.SourceGeneration = generations[1]
		page, err = session.page(liveLogContext(t), read, open)
		if err != nil || page.Content != "replacement\n" || page.Meta.FollowGeneration != generations[1] {
			t.Fatal("rotation reset did not adopt the latest generation", page, err, opens)
		}
	})
}

type closeReleasedSource struct{ closed chan struct{} }

func (s *closeReleasedSource) Read(p []byte) (int, error) {
	<-s.closed
	return copy(p, "changed!\nunverified\n"), io.EOF
}
func (s *closeReleasedSource) Close() error { close(s.closed); return nil }

func TestEOFCheckpointDrainsOwnedLinesBeforeReconnecting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		read := testSourceRead()
		read.args.Limit = new(1)
		text, opens := "first\nsecond\n", 0
		open := func(context.Context, bool) (io.ReadCloser, error) {
			opens++
			return io.NopCloser(strings.NewReader(text)), nil
		}
		session, err := sessions.session(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		first, err := session.page(liveLogContext(t), read, open)
		if err != nil || first.Content != "first\n" {
			t.Fatal(first, err)
		}
		read.args.SourceUID, read.args.SourceOffset, read.args.SourceGeneration = first.Meta.SourceUID, new(first.Meta.SourceOffset), new(first.Meta.FollowGeneration)
		text += "third\n"
		read.entry.SourceBytes = int64(len(text))
		second, err := session.page(liveLogContext(t), read, open)
		if err != nil || second.Content != "second\n" || opens != 1 {
			t.Fatal("checkpoint reconnected before draining owned line", second, err, opens)
		}
		read.args.SourceOffset = new(second.Meta.SourceOffset)
		third, err := session.page(liveLogContext(t), read, open)
		if err != nil || third.Content != "third\n" || opens != 2 {
			t.Fatal("checkpoint lost new output", third, err, opens)
		}
	})
}

func TestRecordedRotationBoundsPendingOldRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		read := testSourceRead()
		source, writer := io.Pipe()
		defer writer.Close()
		open := func(context.Context, bool) (io.ReadCloser, error) { return source, nil }
		session, err := sessions.session(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		first, err := session.page(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		read.args.SourceUID, read.args.SourceOffset, read.args.SourceGeneration = first.Meta.SourceUID, new(first.Meta.SourceOffset), new(first.Meta.FollowGeneration)
		read.entry.SourceGeneration = 1
		for range 60 {
			_, err = session.page(liveLogContext(t), read, open)
			if err != nil {
				break
			}
		}
		if err == nil || publicerr.Classify(err).Reason() != "Live log read timed out." {
			t.Fatal("old generation read had no bounded lifetime", err)
		}
	})
}

func TestRecordedRotationKeepsAvailableChunkForSlowConsumer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		read := testSourceRead()
		source, writer := io.Pipe()
		defer writer.Close()
		open := func(context.Context, bool) (io.ReadCloser, error) { return source, nil }
		session, err := sessions.session(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		first, err := session.page(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		read.args.SourceUID, read.args.SourceOffset, read.args.SourceGeneration = first.Meta.SourceUID, new(first.Meta.SourceOffset), new(first.Meta.FollowGeneration)
		read.entry.SourceGeneration = 1
		if _, err := session.page(liveLogContext(t), read, open); err != nil {
			t.Fatal(err)
		}
		go func() { _, _ = io.WriteString(writer, "old\n"); _ = writer.Close() }()
		synctest.Wait()
		<-time.After(6 * time.Second)
		page, err := session.page(liveLogContext(t), read, open)
		if err != nil || page.Content != "old\n" || page.Meta.Follow || !page.Meta.HasMore || page.Meta.FollowGeneration != first.Meta.FollowGeneration {
			t.Fatal("completed old read expired before its available chunk was consumed", page, err)
		}
	})
}
