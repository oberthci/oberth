package main

import (
	"context"
	"io"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
)

func TestSourceCandidateShortKnownExtentRotates(t *testing.T) {
	for _, native := range []bool{false, true} {
		t.Run(map[bool]string{false: "retained", true: "positional"}[native], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var sessions sourceSessions
				defer sessions.closeRun("")
				read := testSourceRead()
				read.args.SourceOffset = new(int64(6))
				if !native {
					read.entry.State = runlog.Captured
				}
				open := func(context.Context, bool) (io.ReadCloser, error) {
					if native {
						return &ownedSource{Reader: strings.NewReader("new\n")}, nil
					}
					return io.NopCloser(strings.NewReader("new\n")), nil
				}
				session, err := sessions.session(liveLogContext(t), read, open)
				if err != nil {
					t.Fatal(err)
				}
				page, err := session.page(liveLogContext(t), read, open)
				if err == nil || publicerr.Classify(err).ID != "log_source_changed" {
					t.Fatal("short known extent did not invalidate the old cursor", page, err)
				}
			})
		})
	}
}
