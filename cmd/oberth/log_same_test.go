package main

import (
	"context"
	"encoding/json"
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
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

func TestLogSameShortReconnectPrintsEveryLineOnce(t *testing.T) {
	for _, unexpected := range []bool{false, true} {
		for _, failures := range []int{1, 3} {
			t.Run(fmt.Sprintf("unexpected=%t/failures=%d", unexpected, failures), func(t *testing.T) {
				checkLogSameReconnect(t, unexpected, failures)
			})
		}
	}
}

func checkLogSameReconnect(t *testing.T, unexpected bool, failures int) {
	t.Helper()
	f, pods := newShortLogFixture(t, unexpected, failures)
	synctest.Test(t, func(t *testing.T) {
		defer f.reader.owner.sources.closeRun("")
		f.bindApplication(t)
		waits := 0
		f.app.config.Wait = func(ctx context.Context, _ time.Duration) error {
			<-time.After(time.Second)
			waits++
			if waits == 1 {
				f.assertLine(t, "first live line\n")
				f.reader.owner.sources.closeRun(f.run.ID)
				<-time.After(45 * time.Second)
				f.pods.text += "after reconnect\n"
			}
			if strings.Contains(f.out.String(), "after reconnect\n") {
				f.run.Status = stepmodel.RunPassed
				f.setStatus(ctx, t, stepmodel.StepPassed)
			}
			if waits > failures+4 {
				return context.DeadlineExceeded
			}
			return nil
		}
		if code := f.app.run(t.Context(), []string{"log", f.run.ID, "build", "--tail"}); code != 0 {
			t.Fatal(code, f.out.String(), f.diagnostic.String())
		}
		f.assertLine(t, "first live line\n")
		f.assertLine(t, "after reconnect\n")
		if pods.cuts != failures || f.diagnostic.Len() != 0 {
			t.Fatal("short streams were not recovered cleanly", pods.cuts, f.diagnostic.String())
		}
	})
}

func TestMCPLogSameShortReconnectKeepsCursor(t *testing.T) {
	for _, unexpected := range []bool{false, true} {
		t.Run(fmt.Sprint(unexpected), func(t *testing.T) { checkMCPLogSameReconnect(t, unexpected) })
	}
}

func checkMCPLogSameReconnect(t *testing.T, unexpected bool) {
	t.Helper()
	f, pods := newShortLogFixture(t, unexpected, 3)
	synctest.Test(t, func(t *testing.T) {
		defer f.reader.owner.sources.closeRun("")
		server := sourceCursorAPI(t, f)
		q := apicontract.RunLogsArgs{ID: f.run.ID, NodeID: f.entry.NodeID, Container: f.entry.Container, SourceOffset: new(int64(0))}
		var output strings.Builder
		for i := range 8 {
			var page apicontract.LogResult
			if err := json.Unmarshal(heldStatusTool(t, server, "run_logs", q), &page); err != nil {
				t.Fatal(err)
			}
			output.WriteString(page.Content)
			if page.Meta.FollowGeneration != 0 || page.Meta.SourceOffset < *q.SourceOffset {
				t.Fatal("short read changed the source", page.Meta)
			}
			q.SourceUID, q.SourceOffset, q.SourceGeneration = page.Meta.SourceUID, new(page.Meta.SourceOffset), new(page.Meta.FollowGeneration)
			if i == 0 {
				f.pods.text += "after reconnect\n"
			}
			if strings.Contains(output.String(), "after reconnect\n") {
				break
			}
			<-time.After(time.Second)
		}
		if output.String() != "first live line\nafter reconnect\n" || pods.cuts != 3 {
			t.Fatal(output.String(), pods.cuts)
		}
	})
}

func TestLogSameShortReconnectExhaustsExistingBound(t *testing.T) {
	for _, unexpected := range []bool{false, true} {
		t.Run(fmt.Sprint(unexpected), func(t *testing.T) {
			f, pods := newShortLogFixture(t, unexpected, 100)
			synctest.Test(t, func(t *testing.T) {
				defer f.reader.owner.sources.closeRun("")
				q := apicontract.RunLogsArgs{ID: f.run.ID, NodeID: f.entry.NodeID, Container: f.entry.Container, SourceOffset: new(int64(0))}
				for range 20 {
					page, err := f.reader.Read(liveLogContext(t), f.run, q)
					if err != nil {
						if publicerr.Classify(err).Reason() != "Live log is unavailable." || pods.cuts != sourceEOFReopens {
							t.Fatal("wrong short-stream refusal or bound", err, pods.cuts)
						}
						return
					}
					q.SourceUID, q.SourceOffset, q.SourceGeneration = page.Meta.SourceUID, new(page.Meta.SourceOffset), new(page.Meta.FollowGeneration)
					<-time.After(time.Second)
				}
				t.Fatal("short stream recovery was unbounded")
			})
		})
	}
}

func TestLogSameStoppedShortStreamRecovers(t *testing.T) {
	for _, unexpected := range []bool{false, true} {
		for _, failures := range []int{1, 3} {
			t.Run(fmt.Sprintf("unexpected=%t/failures=%d", unexpected, failures), func(t *testing.T) {
				checkLogSameStoppedStream(t, unexpected, failures)
			})
		}
	}
}

func checkLogSameStoppedStream(t *testing.T, unexpected bool, failures int) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		read := testSourceRead()
		read.args.SourceOffset, read.args.SourceStopped = new(int64(6)), true
		opens := 0
		open := stoppedShortLogOpener(unexpected, failures, &opens)
		session, err := sessions.session(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		for range 8 {
			page, err := session.page(liveLogContext(t), read, open)
			if err != nil || page.Meta.FollowGeneration != 0 {
				t.Fatal("short final read reset source", page, err)
			}
			if !page.Meta.Follow {
				if page.Content != "last fragment" || opens != failures+1 {
					t.Fatal("final source lost its continuation", page, opens)
				}
				return
			}
			if page.Content != "" || page.Meta.HasMore || page.Meta.SourceOffset != 6 {
				t.Fatal("short stream advanced or spun the final cursor", page)
			}
			<-time.After(time.Second)
		}
		t.Fatal("final source did not recover")
	})
}

func stoppedShortLogOpener(unexpected bool, failures int, opens *int) func(context.Context, bool) (io.ReadCloser, error) {
	return func(context.Context, bool) (io.ReadCloser, error) {
		*opens++
		body, end := "first\nlast fragment", io.EOF
		if *opens <= failures {
			body = "first"
			if unexpected {
				end = io.ErrUnexpectedEOF
			}
		}
		return &shortLogStream{Reader: strings.NewReader(body), end: end}, nil
	}
}

func TestLogSameRecordedRotationDrainsInterruptedFragment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		read := testSourceRead()
		open := func(context.Context, bool) (io.ReadCloser, error) {
			return &shortLogStream{Reader: strings.NewReader("first\nfragment"), end: io.ErrUnexpectedEOF}, nil
		}
		session, err := sessions.session(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		first, err := session.page(liveLogContext(t), read, open)
		if err != nil || first.Content != "first\n" {
			t.Fatal(first, err)
		}
		read.args.SourceUID, read.args.SourceOffset, read.args.SourceGeneration = first.Meta.SourceUID, new(first.Meta.SourceOffset), new(first.Meta.FollowGeneration)
		read.entry.SourceGeneration = 1
		last, err := session.page(liveLogContext(t), read, open)
		if err != nil || last.Content != "fragment" || last.Meta.Follow || !last.Meta.HasMore {
			t.Fatal("recorded rotation did not drain the interrupted old fragment", last, err)
		}
	})
}

func TestLogSameRestartCountRejectsIdenticalPrefix(t *testing.T) {
	held, transport, _ := heldLogReader(t)
	transport.Object.Status.ContainerStatuses[0].Ready = false
	transport.text, transport.endFollow = "first\npartial", true
	held.owner.native = argojob.New(held.config)
	reader := serverLogs{held.owner}
	synctest.Test(t, func(t *testing.T) {
		defer held.owner.sources.closeRun("")
		q := apicontract.RunLogsArgs{ID: held.run.ID, NodeID: "node", Container: "main", SourceOffset: new(int64(0))}
		first, err := reader.Read(liveLogContext(t), held.run, q)
		if err != nil || first.Content != "first\n" {
			t.Fatal(first, err)
		}
		q.SourceUID, q.SourceOffset, q.SourceGeneration = first.Meta.SourceUID, new(first.Meta.SourceOffset), new(first.Meta.FollowGeneration)
		transport.Object.Status.ContainerStatuses[0].RestartCount++
		if _, err = reader.Read(liveLogContext(t), held.run, q); err == nil || publicerr.Classify(err).ID != "log_source_changed" {
			t.Fatal("same bytes hid a restarted container", err)
		}
		q.SourceOffset, q.SourceGeneration = new(int64(0)), nil
		replacement, err := reader.Read(liveLogContext(t), held.run, q)
		if err != nil || replacement.Content != "first\n" || replacement.Meta.FollowGeneration != 1 {
			t.Fatal("restarted container did not start a new source", replacement, err)
		}
	})
}

func TestLogSameGenerationNeverRepeatsImmediateEmptyPage(t *testing.T) {
	for _, state := range []runlog.CaptureState{runlog.Following, runlog.Captured} {
		t.Run(string(state), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkLogSameGenerationPages(t, state) })
		})
	}
}

func TestLogSameRestartCountAfterInitialShortCandidate(t *testing.T) {
	f, pods := newShortLogFixture(t, false, 1)
	pods.follows = 1
	synctest.Test(t, func(t *testing.T) {
		defer f.reader.owner.sources.closeRun("")
		q := apicontract.RunLogsArgs{ID: f.run.ID, NodeID: "node", Container: "main", SourceOffset: new(int64(6))}
		first, err := f.reader.Read(liveLogContext(t), f.run, q)
		if err != nil || first.Content != "" || !first.Meta.Follow {
			t.Fatal(first, err)
		}
		q.SourceUID, q.SourceGeneration = first.Meta.SourceUID, new(first.Meta.FollowGeneration)
		pods.Object.Status.ContainerStatuses[0].RestartCount++
		<-time.After(time.Second)
		if _, err = f.reader.Read(liveLogContext(t), f.run, q); err == nil || publicerr.Classify(err).ID != "log_source_changed" {
			t.Fatal("short replay forgot the observed container identity", err)
		}
	})
}

func checkLogSameGenerationPages(t *testing.T, state runlog.CaptureState) {
	t.Helper()
	var sessions sourceSessions
	defer sessions.closeRun("")
	read, opens := testSourceRead(), 0
	open := func(context.Context, bool) (io.ReadCloser, error) {
		opens++
		body := "first\nold fragment"
		if opens > 1 {
			body = "fir"
		}
		if read.entry.SourceGeneration > 0 {
			body = "replacement\n"
		}
		return &shortLogStream{Reader: strings.NewReader(body), end: io.EOF}, nil
	}
	session, err := sessions.session(liveLogContext(t), read, open)
	if err != nil {
		t.Fatal(err)
	}
	stalled := false
	var output strings.Builder
	for i := range 12 {
		if i == 4 {
			read.entry.SourceGeneration, read.entry.State = 1, state
		}
		page, err := session.page(liveLogContext(t), read, open)
		if err != nil && publicerr.Classify(err).ID == "log_source_changed" {
			read.args.SourceOffset, read.args.SourceGeneration = new(int64(0)), nil
			stalled = false
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		stalled = logSamePageStalled(t, page, *read.args.SourceOffset, stalled)
		output.WriteString(page.Content)
		read.args.SourceOffset, read.args.SourceGeneration = new(page.Meta.SourceOffset), new(page.Meta.FollowGeneration)
		if output.String() == "first\nold fragmentreplacement\n" {
			return
		}
		if !page.Meta.HasMore {
			<-time.After(time.Second)
		}
	}
	t.Fatal("generation failed to advance", output.String())
}

func logSamePageStalled(t *testing.T, page apicontract.LogResult, offset int64, previous bool) bool {
	t.Helper()
	idle := page.Meta.HasMore && page.Meta.SourceOffset == offset && page.Content == ""
	if idle && previous {
		t.Fatal("two immediate pages made no progress", page.Meta)
	}
	return idle
}

func TestLogSamePendingCandidateSwitchesToFinalSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		read := testSourceRead()
		read.args.SourceOffset = new(int64(6))
		pending, writer := io.Pipe()
		defer writer.Close()
		opens := 0
		open := func(_ context.Context, follow bool) (io.ReadCloser, error) {
			opens++
			if follow {
				return pending, nil
			}
			return &shortLogStream{Reader: strings.NewReader("first\nfinal fragment"), end: io.EOF}, nil
		}
		session, err := sessions.session(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		first, err := session.page(liveLogContext(t), read, open)
		if err != nil || first.Content != "" || !first.Meta.Follow {
			t.Fatal(first, err)
		}
		read.args.SourceStopped = true
		last, err := session.page(liveLogContext(t), read, open)
		if err != nil || last.Content != "final fragment" || last.Meta.Follow || opens != 2 {
			t.Fatal("pending live candidate prevented the final snapshot", last, err, opens)
		}
	})
}

type shortLogPods struct {
	*liveLogPods
	unexpected              bool
	failures, cuts, follows int
}

func newShortLogFixture(t *testing.T, unexpected bool, failures int) (*runningTailFixture, *shortLogPods) {
	t.Helper()
	held, transport, _ := heldLogReader(t)
	transport.Object.Status.ContainerStatuses[0].Ready = false
	transport.text, transport.endFollow = "first live line\n", true
	pods := &shortLogPods{liveLogPods: transport.liveLogPods, unexpected: unexpected, failures: failures}
	held.config.Pods = pods
	held.owner.native = argojob.New(held.config)
	entries, err := held.owner.c.logs.Containers(t.Context(), held.run.ID)
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	f := &runningTailFixture{reader: serverLogs{held.owner}, run: held.run, pods: transport.liveLogPods, entry: entries[0]}
	f.setStatus(t.Context(), t, stepmodel.StepRunning)
	return f, pods
}

func (p *shortLogPods) Logs(ctx context.Context, name string, options core.PodLogOptions) (io.ReadCloser, error) {
	if options.Follow {
		p.follows++
		if p.follows > 1 && p.cuts < p.failures {
			p.cuts++
			err := io.EOF
			if p.unexpected {
				err = io.ErrUnexpectedEOF
			}
			return &shortLogStream{Reader: strings.NewReader("first"), end: err}, nil
		}
	}
	return p.liveLogPods.Logs(ctx, name, options)
}

type shortLogStream struct {
	Reader *strings.Reader
	end    error
}

func (s *shortLogStream) Read(p []byte) (int, error) {
	n, err := s.Reader.Read(p)
	if err == io.EOF {
		err = s.end
	}
	return n, err
}

func (*shortLogStream) Close() error { return nil }
