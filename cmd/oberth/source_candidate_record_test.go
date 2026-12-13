package main

import (
	"context"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestSourceCandidatePreservesOmittedRecordState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		prefix := strings.Repeat("x\n", 4<<20)
		body := prefix + "lead\n" + strings.Repeat("z", sourceBufferBytes) + "suffix\nkeep\n"
		read := testSourceRead()
		read.args.SourceOffset = new(int64(len(prefix)))
		read.args.Limit = new(1)
		open := func(context.Context, bool) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(body)), nil }
		s, err := sessions.session(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		for range 100 {
			p, err := s.page(liveLogContext(t), read, open)
			if err != nil {
				t.Fatal(err)
			}
			out.WriteString(p.Content)
			read.args.SourceOffset = new(p.Meta.SourceOffset)
			if p.Content == "lead\n" {
				read.args.SourceStopped = true
			}
			if !p.Meta.Follow && !p.Meta.HasMore {
				break
			}
			if !p.Meta.HasMore {
				<-time.After(time.Second)
			}
		}
		if out.String() != "lead\nkeep\n" {
			t.Fatalf("candidate restored stale record state: output_bytes=%d suffix_printed=%t keep_count=%d", out.Len(), strings.Contains(out.String(), "suffix\n"), strings.Count(out.String(), "keep\n"))
		}
	})
}
