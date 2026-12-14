package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/runlog"
)

func TestLogAgainLongLineEOFBoundary(t *testing.T) {
	for _, size := range []int{sourceBufferBytes - 1, 2*sourceBufferBytes - runlog.MaxRecordBytes - 1, 3*sourceBufferBytes + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) { checkLongLineEOFBoundary(t, size) })
	}
}

func checkLongLineEOFBoundary(t *testing.T, size int) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		read := testSourceRead()
		real := strings.Repeat("x", size)
		open := func(_ context.Context, follow bool) (io.ReadCloser, error) {
			body := real
			if follow {
				body += "failed to create fsnotify watcher: too many open files"
			}
			return &shortLogStream{Reader: strings.NewReader(body), end: io.EOF}, nil
		}
		s, err := sessions.session(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		var output strings.Builder
		for i := range 20 {
			if i == 4 {
				real += "x\nkeep\n"
			}
			page, err := s.page(liveLogContext(t), read, open)
			if err != nil || len(s.buffer) > sourceBufferBytes {
				t.Fatal(i, len(s.buffer), err)
			}
			output.WriteString(page.Content)
			read.args.SourceOffset = new(page.Meta.SourceOffset)
			<-time.After(time.Second)
		}
		read.args.SourceStopped = true
		page, err := s.page(liveLogContext(t), read, open)
		output.WriteString(page.Content)
		if err != nil || output.String() != "keep\n" {
			t.Fatal(output.String(), err)
		}
	})
}
