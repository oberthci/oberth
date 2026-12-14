package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
)

func TestSourceGenerationEndDiscardsPendingLiveFragment(t *testing.T) {
	for _, state := range []runlog.CaptureState{runlog.Following, runlog.Captured} {
		for _, ending := range []error{io.EOF, io.ErrUnexpectedEOF} {
			t.Run(fmt.Sprintf("%s/%v", state, ending), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) { checkGenerationEndFragment(t, state, ending) })
			})
		}
	}
}

func checkGenerationEndFragment(t *testing.T, state runlog.CaptureState, ending error) {
	t.Helper()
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
		return io.NopCloser(strings.NewReader("replacement\n")), nil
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
		_ = writer.CloseWithError(ending)
	}()
	synctest.Wait()
	read.entry.SourceGeneration, read.entry.State = 1, state
	last, err := s.page(liveLogContext(t), read, open)
	if err != nil || last.Content != "real\n" || last.Meta.Follow || !last.Meta.HasMore {
		t.Fatal("recorded end trusted a pending live suffix", last, err)
	}
	read.args.SourceOffset = new(last.Meta.SourceOffset)
	checkGenerationReplacement(t, s, read, open)
}

func checkGenerationReplacement(t *testing.T, s *sourceSession, read sourceRead, open func(context.Context, bool) (io.ReadCloser, error)) {
	t.Helper()
	if _, err := s.page(liveLogContext(t), read, open); publicerr.Classify(err).ID != "log_source_changed" {
		t.Fatal("recorded replacement did not reset once", err)
	}
	read.args.SourceOffset, read.args.SourceGeneration = new(int64(0)), nil
	replacement, err := s.page(liveLogContext(t), read, open)
	if err != nil || replacement.Content != "replacement\n" || replacement.Meta.FollowGeneration != 1 {
		t.Fatal("recorded replacement did not continue", replacement, err)
	}
}
