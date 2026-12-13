package main

import (
	"context"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestSourceRecordedStopWinsAtEOFRecoveryLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		opens := 0
		open := func(context.Context, bool) (io.ReadCloser, error) {
			opens++
			return io.NopCloser(strings.NewReader("fragment")), nil
		}
		read := testSourceRead()
		session, err := sessions.session(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i <= sourceEOFReopens; i++ {
			page, err := session.page(liveLogContext(t), read, open)
			if err != nil || page.Content != "" || !page.Meta.Follow {
				t.Fatal("ended before final drain", i, page, err)
			}
			read.args.SourceOffset = new(page.Meta.SourceOffset)
			if i < sourceEOFReopens {
				<-time.After(time.Second)
			}
		}
		if opens != sourceEOFReopens+1 {
			t.Fatal("recovery limit was not exercised", opens)
		}
		read.args.SourceStopped = true
		page, err := session.page(liveLogContext(t), read, open)
		if err != nil || page.Content != "fragment" || page.Meta.Follow || opens != sourceEOFReopens+2 {
			t.Fatal("recovery limit blocked the final snapshot", page, err, opens)
		}
	})
}
