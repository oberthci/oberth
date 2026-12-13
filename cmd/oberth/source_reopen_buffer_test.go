package main

import (
	"context"
	"io"
	"strings"
	"testing"
)

func TestSourceInputReopenKeepsBufferedLineAcrossLargePrefix(t *testing.T) {
	for _, stop := range []bool{false, true} {
		t.Run(map[bool]string{false: "continuous", true: "terminal_reopen"}[stop], func(t *testing.T) {
			checkSourceInputReopen(t, stop)
		})
	}
}

func checkSourceInputReopen(t *testing.T, stop bool) {
	t.Helper()
	var sessions sourceSessions
	defer sessions.closeRun("")
	body := strings.Repeat("x", sourceBufferBytes+100000) + "\nlead\nkeep\n"
	read := testSourceRead()
	read.args.Limit = new(1)
	open := func(context.Context, bool) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(body)), nil }
	s, err := sessions.session(liveLogContext(t), read, open)
	if err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	sawLead := false
	for range 10 {
		page, err := s.page(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		output.WriteString(page.Content)
		read.args.SourceOffset = new(page.Meta.SourceOffset)
		if page.Content == "lead\n" {
			sawLead = true
			read.args.SourceStopped = stop
		}
		if strings.Contains(output.String(), "keep\n") || !page.Meta.Follow && !page.Meta.HasMore {
			break
		}
	}
	if !sawLead || output.String() != "lead\nkeep\n" {
		t.Fatalf("buffered output lost: %q, want lead and keep", output.String())
	}
}
