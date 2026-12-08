package main

import (
	"context"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestFinalSourceDeadlineAllowsContinuingProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		input, writer := io.Pipe()
		stop, done := make(chan struct{}), make(chan struct{})
		defer func() { close(stop); _ = writer.Close(); sessions.closeRun(""); <-done }()
		go writeSlowSource(writer, stop, done)
		ctx := apicontract.WithNativeLogReservation(t.Context(), func() (func(), error) { return func() {}, nil })
		read := testSourceRead()
		read.args.SourceStopped = true
		session, err := sessions.session(ctx, read, func(context.Context, bool) (io.ReadCloser, error) { return input, nil })
		if err != nil {
			t.Fatal(err)
		}
		var output strings.Builder
		for range 150 {
			page, err := session.page(ctx, read, nil)
			if err != nil {
				t.Fatal("progressing source timed out", err, output.String())
			}
			output.WriteString(page.Content)
			read.args.SourceOffset = new(page.Meta.SourceOffset)
			read.args.SourceUID = page.Meta.SourceUID
			if !page.Meta.Follow && !page.Meta.HasMore {
				break
			}
		}
		if output.String() != "one\ntwo\nthree\n" {
			t.Fatal("progressing source lost bytes", output.String())
		}
	})
}

func writeSlowSource(writer *io.PipeWriter, stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	defer writer.Close()
	for _, line := range []string{"one\n", "two\n", "three\n"} {
		select {
		case <-stop:
			return
		case <-time.After(4 * time.Second):
		}
		if _, err := io.WriteString(writer, line); err != nil {
			return
		}
	}
}
