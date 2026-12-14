package main

import (
	"context"
	"io"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/runlog"
)

func TestSourceArchiveDiscardsPendingLiveFragment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		source, writer := io.Pipe()
		defer writer.Close()
		opens := 0
		open := func(context.Context, bool) (io.ReadCloser, error) {
			opens++
			if opens == 1 {
				return source, nil
			}
			return retainedSource{&ownedSource{Reader: strings.NewReader("real\nfinal")}}, nil
		}
		read := testSourceRead()
		s, err := sessions.session(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		first, err := s.page(liveLogContext(t), read, open)
		if err != nil || first.Content != "" {
			t.Fatal(first, err)
		}
		read.args.SourceUID, read.args.SourceGeneration = first.Meta.SourceUID, new(first.Meta.FollowGeneration)
		go func() {
			_, _ = io.WriteString(writer, "real\nfailed to create fsnotify watcher: too many open files")
			_ = writer.Close()
		}()
		synctest.Wait()
		read.entry.State, read.entry.SourceBytes = runlog.Captured, int64(len("real\nfinal"))
		last, err := s.page(liveLogContext(t), read, open)
		if err != nil || last.Content != "real\nfinal" || last.Meta.Follow || last.Meta.HasMore {
			t.Fatal("archive handoff retained a live suffix or skipped the final record", last, err)
		}
	})
}
