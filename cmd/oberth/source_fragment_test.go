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

func TestSourceLiveEOFRereadsUnfinishedRecord(t *testing.T) {
	for _, offset := range []int64{0, 3} {
		t.Run(fmt.Sprint(offset), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var sessions sourceSessions
				defer sessions.closeRun("")
				read := testSourceRead()
				read.args.SourceOffset = new(offset)
				body := "partial"
				open := func(context.Context, bool) (io.ReadCloser, error) {
					return &shortLogStream{Reader: strings.NewReader(body), end: io.EOF}, nil
				}
				s, err := sessions.session(liveLogContext(t), read, open)
				if err != nil {
					t.Fatal(err)
				}
				page, err := s.page(liveLogContext(t), read, open)
				if err != nil || page.Content != "" || page.Meta.SourceOffset != offset {
					t.Fatal(page, err)
				}
				read.args.SourceUID, read.args.SourceGeneration = page.Meta.SourceUID, new(page.Meta.FollowGeneration)
				body += " final fragment"
				read.args.SourceStopped = true
				page, err = s.page(liveLogContext(t), read, open)
				if err != nil || page.Content != body[offset:] || page.Meta.Follow {
					t.Fatal(page, err)
				}
			})
		})
	}
}

func TestSourceLiveEOFPacesRepeatedFragments(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		read := testSourceRead()
		opens := 0
		open := func(_ context.Context, follow bool) (io.ReadCloser, error) {
			opens++
			body := "first\nfinal fragment"
			if follow {
				body = "first\nfailed to create fsnotify watcher: too many open files"
			}
			return &shortLogStream{Reader: strings.NewReader(body), end: io.EOF}, nil
		}
		s, err := sessions.session(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		var output strings.Builder
		for range 1800 {
			page, err := s.page(liveLogContext(t), read, open)
			if err != nil || !page.Meta.Follow || page.Meta.FollowGeneration != 0 {
				t.Fatal(page, err)
			}
			output.WriteString(page.Content)
			read.args.SourceOffset = new(page.Meta.SourceOffset)
			<-time.After(time.Second)
		}
		read.args.SourceStopped = true
		last, err := s.page(liveLogContext(t), read, open)
		output.WriteString(last.Content)
		if err != nil || last.Meta.Follow || output.String() != "first\nfinal fragment" || opens > 17 {
			t.Fatal("refusal repeated output or bypassed pacing", output.String(), opens, err)
		}
	})
}

func TestSourceLiveEOFLongRecordKeepsOmission(t *testing.T) {
	for _, size := range []int{int(runlog.MaxRecordBytes) + 1, 3*sourceBufferBytes + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkLiveEOFLongRecord(t, size) })
		})
	}
}

func checkLiveEOFLongRecord(t *testing.T, size int) {
	t.Helper()
	var sessions sourceSessions
	defer sessions.closeRun("")
	read := testSourceRead()
	body := strings.Repeat("x", size)
	open := func(context.Context, bool) (io.ReadCloser, error) {
		return &shortLogStream{Reader: strings.NewReader(body), end: io.EOF}, nil
	}
	s, err := sessions.session(liveLogContext(t), read, open)
	if err != nil {
		t.Fatal(err)
	}
	for range 12 {
		page, err := s.page(liveLogContext(t), read, open)
		if err != nil || page.Content != "" || len(s.buffer) > sourceBufferBytes {
			t.Fatal(page, err)
		}
		read.args.SourceOffset = new(page.Meta.SourceOffset)
		<-time.After(time.Second)
	}
	body += "\nkeep\nlast fragment"
	read.args.SourceStopped = true
	var output strings.Builder
	for range 12 {
		page, err := s.page(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		output.WriteString(page.Content)
		read.args.SourceOffset = new(page.Meta.SourceOffset)
		if !page.Meta.Follow && !page.Meta.HasMore {
			break
		}
	}
	if output.String() != "keep\nlast fragment" {
		t.Fatal("long record leaked or lost its successor", output.String())
	}
}
