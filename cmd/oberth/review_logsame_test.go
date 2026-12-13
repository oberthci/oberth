package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	core "k8s.io/api/core/v1"
)

func TestReviewLogSameChangedPrefixAfterShortReplay(t *testing.T) {
	for _, end := range []error{io.EOF, io.ErrUnexpectedEOF} {
		t.Run(end.Error(), func(t *testing.T) { checkReviewLogSameChangedPrefix(t, end) })
	}
}

func checkReviewLogSameChangedPrefix(t *testing.T, end error) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		read := testSourceRead()
		opens := 0
		open := reviewLogSameOpener([3]string{"old\npartial", "NEW\n", "NEW\npartial suffix\n"}, end, &opens)
		s, err := sessions.session(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		page, err := s.page(liveLogContext(t), read, open)
		if err != nil || page.Content != "old\n" {
			t.Fatal(page, err)
		}
		read.args.SourceOffset = new(page.Meta.SourceOffset)
		for range 4 {
			page, err = s.page(liveLogContext(t), read, open)
			if err != nil {
				if publicerr.Classify(err).ID != "log_source_changed" {
					t.Fatal(err)
				}
				t.Logf("replacement detected after %d opens", opens)
				return
			}
			if page.Content != "" {
				t.Fatalf("replacement continued at old offset: content=%q generation=%d opens=%d", page.Content, page.Meta.FollowGeneration, opens)
			}
			<-time.After(time.Second)
		}
		t.Fatal("replacement not detected")
	})
}

func TestReviewLogSameAlternatingEndsBound(t *testing.T) {
	synctest.Test(t, checkReviewLogSameAlternatingEnds)
}

func checkReviewLogSameAlternatingEnds(t *testing.T) {
	t.Helper()
	var sessions sourceSessions
	defer sessions.closeRun("")
	read := testSourceRead()
	opens := 0
	open := func(context.Context, bool) (io.ReadCloser, error) {
		opens++
		body, ending := "first\n", io.EOF
		if opens > 1 {
			body = "fir"
			if opens%2 == 0 {
				ending = io.ErrUnexpectedEOF
			}
		}
		return &shortLogStream{Reader: strings.NewReader(body), end: ending}, nil
	}
	s, err := sessions.session(liveLogContext(t), read, open)
	if err != nil {
		t.Fatal(err)
	}
	for range 15 {
		page, err := s.page(liveLogContext(t), read, open)
		if err != nil {
			if publicerr.Classify(err).Reason() != "Live log is unavailable." || opens != 11 {
				t.Fatal(opens, err)
			}
			t.Logf("alternating cut/clean EOF refused after %d total opens", opens)
			return
		}
		if page.Meta.FollowGeneration != 0 {
			t.Fatal(page.Meta)
		}
		read.args.SourceOffset = new(page.Meta.SourceOffset)
		<-time.After(time.Second)
	}
	t.Fatal("unbounded alternating ends")
}

func TestReviewLogSameCutWithinUTF8AndLine(t *testing.T) {
	for _, cut := range []int{8, 9, 10, 11} {
		for _, ending := range []error{io.EOF, io.ErrUnexpectedEOF} {
			t.Run(fmt.Sprintf("%d/%v", cut, ending), func(t *testing.T) { checkReviewLogSameCut(t, cut, ending) })
		}
	}
}

func checkReviewLogSameCut(t *testing.T, cut int, ending error) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		read := testSourceRead()
		whole := "first\nA€界 suffix\nlast\n"
		opens := 0
		open := func(context.Context, bool) (io.ReadCloser, error) {
			opens++
			body, end := whole, io.EOF
			if opens == 1 {
				body, end = whole[:cut], ending
			}
			return &shortLogStream{Reader: strings.NewReader(body), end: end}, nil
		}
		s, err := sessions.session(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		var got strings.Builder
		for range 5 {
			page, err := s.page(liveLogContext(t), read, open)
			if err != nil {
				t.Fatal(err)
			}
			got.WriteString(page.Content)
			read.args.SourceOffset = new(page.Meta.SourceOffset)
			if got.String() == whole {
				return
			}
			<-time.After(time.Second)
		}
		t.Fatalf("cut lost or duplicated bytes: %q", got.String())
	})
}

func TestReviewLogSameInterruptedFragmentThenGeneration(t *testing.T) {
	for _, state := range []runlog.CaptureState{runlog.Following, runlog.Captured} {
		for _, ending := range []error{io.EOF, io.ErrUnexpectedEOF} {
			t.Run(fmt.Sprintf("%s/%v", state, ending), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) { checkReviewLogSameGeneration(t, state, ending) })
			})
		}
	}
}

func checkReviewLogSameGeneration(t *testing.T, state runlog.CaptureState, cutEnd error) {
	t.Helper()
	var sessions sourceSessions
	defer sessions.closeRun("")
	read := testSourceRead()
	opens := 0
	open := reviewLogSameOpener([3]string{"first\nold fragment", "fir", "replacement\n"}, cutEnd, &opens)
	s, err := sessions.session(liveLogContext(t), read, open)
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.page(liveLogContext(t), read, open)
	if err != nil || first.Content != "first\n" {
		t.Fatal(first, err)
	}
	read.args.SourceOffset = new(first.Meta.SourceOffset)
	cut, err := s.page(liveLogContext(t), read, open)
	if err != nil || cut.Content != "" {
		t.Fatal(cut, err)
	}
	read.entry.SourceGeneration = 1
	read.entry.State = state
	for range 20 {
		page, err := s.page(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		if page.Content == "old fragment" {
			return
		}
		if !page.Meta.HasMore || page.Meta.SourceOffset != 6 {
			t.Fatal("unexpected handoff cursor", page.Meta)
		}
		if page.Content != "" {
			t.Fatalf("unexpected old fragment %q", page.Content)
		}
		read.args.SourceOffset = new(page.Meta.SourceOffset)
		<-time.After(time.Second)
	}
	t.Fatalf("recorded replacement stuck behind interrupted fragment: opens=%d offset=%d buffer=%q generation=%d", opens, s.offset, s.buffer, s.generation)
}

type reviewLogSamePods struct {
	*liveLogPods
	opens  int
	ending error
}

func (p *reviewLogSamePods) Logs(context.Context, string, core.PodLogOptions) (io.ReadCloser, error) {
	p.opens++
	body, ending := "old\npartial", io.EOF
	if p.opens == 2 {
		body, ending = "NEW\n", p.ending
	}
	if p.opens >= 3 {
		body = "NEW\npartial suffix\n"
	}
	return &shortLogStream{Reader: strings.NewReader(body), end: ending}, nil
}

func TestReviewLogSameNativeReplacement(t *testing.T) {
	for _, restart := range []bool{false, true} {
		for _, end := range []error{io.EOF, io.ErrUnexpectedEOF} {
			t.Run(fmt.Sprintf("restart=%t/%v", restart, end), func(t *testing.T) { checkReviewLogSameNative(t, restart, end) })
		}
	}
}

func checkReviewLogSameNative(t *testing.T, restart bool, end error) {
	t.Helper()
	f, pods, _ := heldLogReader(t)
	pods.Object.Status.ContainerStatuses[0].Ready = false
	native := &reviewLogSamePods{liveLogPods: pods.liveLogPods, ending: end}
	f.config.Pods = native
	f.owner.native = argojob.New(f.config)
	reader := serverLogs{f.owner}
	synctest.Test(t, func(t *testing.T) {
		defer f.owner.sources.closeRun("")
		q := apicontract.RunLogsArgs{ID: f.run.ID, NodeID: "node", Container: "main", SourceOffset: new(int64(0))}
		first, err := reader.Read(liveLogContext(t), f.run, q)
		if err != nil || first.Content != "old\n" {
			t.Fatal(first, err)
		}
		q.SourceUID, q.SourceOffset, q.SourceGeneration = first.Meta.SourceUID, new(first.Meta.SourceOffset), new(first.Meta.FollowGeneration)
		if restart {
			pods.Object.Status.ContainerStatuses[0].RestartCount++
		}
		for range 4 {
			page, err := reader.Read(liveLogContext(t), f.run, q)
			if err != nil {
				if publicerr.Classify(err).ID != "log_source_changed" {
					t.Fatal(err)
				}
				t.Logf("native replacement detected at open %d", native.opens)
				return
			}
			if page.Content != "" {
				t.Fatalf("native replacement resumed under old cursor: content=%q generation=%d restart_count=%d opens=%d", page.Content, page.Meta.FollowGeneration, pods.Object.Status.ContainerStatuses[0].RestartCount, native.opens)
			}
			<-time.After(time.Second)
		}
		t.Fatal("native replacement not detected")
	})
}

func TestReviewLogSameMaskedBytesAndPattern(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		read := testSourceRead()
		read.args.Pattern = new("token=")
		opens := 0
		open := func(context.Context, bool) (io.ReadCloser, error) {
			opens++
			body, end := "first\ntoken=*** value\nlast\n", io.EOF
			if opens == 1 {
				body, end = "first\ntoken=*", io.ErrUnexpectedEOF
			}
			return &shortLogStream{Reader: strings.NewReader(body), end: end}, nil
		}
		s, err := sessions.session(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		var got strings.Builder
		for range 4 {
			page, err := s.page(liveLogContext(t), read, open)
			if err != nil {
				t.Fatal(err)
			}
			got.WriteString(page.Content)
			read.args.SourceOffset = new(page.Meta.SourceOffset)
			if got.String() == "token=*** value\n" {
				return
			}
			<-time.After(time.Second)
		}
		t.Fatalf("masked/pattern output changed: %q", got.String())
	})
}

func reviewLogSameOpener(bodies [3]string, cutEnd error, opens *int) func(context.Context, bool) (io.ReadCloser, error) {
	return func(context.Context, bool) (io.ReadCloser, error) {
		*opens++
		body, ending := bodies[0], io.EOF
		if *opens == 2 {
			body, ending = bodies[1], cutEnd
		}
		if *opens > 2 {
			body = bodies[2]
		}
		return &shortLogStream{Reader: strings.NewReader(body), end: ending}, nil
	}
}
