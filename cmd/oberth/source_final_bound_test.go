package main

import (
	"context"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestSourceStoppedShortStreamEnds(t *testing.T) {
	for _, ending := range []error{io.EOF, io.ErrUnexpectedEOF} {
		for _, live := range []bool{false, true} {
			name := ending.Error()
			if live {
				name += "/after-live-recovery"
			}
			t.Run(name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) { checkStoppedShortStream(t, ending, live) })
			})
		}
	}
}

func checkStoppedShortStream(t *testing.T, ending error, live bool) {
	t.Helper()
	var sessions sourceSessions
	defer sessions.closeRun("")
	read := testSourceRead()
	read.args.SourceOffset, read.args.SourceStopped = new(int64(6)), !live
	opens := 0
	open := func(context.Context, bool) (io.ReadCloser, error) {
		opens++
		return &shortLogStream{Reader: strings.NewReader("first"), end: ending}, nil
	}
	session, err := sessions.session(liveLogContext(t), read, open)
	if err != nil {
		t.Fatal(err)
	}
	if live {
		waitShortLiveSource(t, session, read, open)
	}
	read.args.SourceStopped = true
	before := opens
	for range 15 {
		page, err := session.page(liveLogContext(t), read, open)
		if err != nil {
			if publicerr.Classify(err).Reason() != "Live log is unavailable." || opens-before > 10 {
				t.Fatal("incorrect final recovery bound", opens-before, err)
			}
			return
		}
		if !page.Meta.Follow || page.Content != "" || page.Meta.SourceOffset != 6 {
			t.Fatal("unverified source reported complete or moved the cursor", page)
		}
		<-time.After(time.Second)
	}
	t.Fatal("stopped source did not end", opens-before)
}

func waitShortLiveSource(t *testing.T, session *sourceSession, read sourceRead, open func(context.Context, bool) (io.ReadCloser, error)) {
	t.Helper()
	for range 100 {
		page, err := session.page(liveLogContext(t), read, open)
		if err != nil || !page.Meta.Follow {
			t.Fatal(page, err)
		}
		<-time.After(time.Second)
	}
}
