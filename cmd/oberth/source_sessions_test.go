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
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestSourceCloseCannotCloseAnotherRun(t *testing.T) {
	f := newRunningTailFixture(t)
	q := apicontract.RunLogsArgs{ID: f.run.ID, NodeID: f.entry.NodeID, Container: f.entry.Container, SourceOffset: new(int64(0))}
	page, err := f.reader.Read(liveLogContext(t), f.run, q)
	if err != nil {
		t.Fatal(err)
	}
	q.SourceUID, q.SourceClose = page.Meta.SourceUID, true
	other := f.run
	other.ID = "other-run"
	if _, err := f.reader.readSourceLogs(liveLogContext(t), other, q); err == nil {
		t.Fatal("another run closed the source cursor")
	}
	q.SourceClose = false
	q.SourceOffset = new(page.Meta.SourceOffset)
	if _, err := f.reader.Read(liveLogContext(t), f.run, q); err != nil {
		t.Fatal("foreign close damaged original cursor", err)
	}
}

type ownedSource struct {
	*strings.Reader
	closed int
}

func (s *ownedSource) Close() error { s.closed++; return nil }

func testSourceRead() sourceRead {
	return sourceRead{run: stateport.Run{}, entry: runlog.ContainerLog{NodeID: "node", PodUID: "pod", Container: "main", State: runlog.Following}, args: apicontract.RunLogsArgs{NodeID: "node", Container: "main", SourceOffset: new(int64(0))}}
}

func TestSourceCursorExpiresAndReleasesItsReservation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		active := 0
		ctx := apicontract.WithNativeLogReservation(t.Context(), func() (func(), error) { active++; return func() { active-- }, nil })
		source := &ownedSource{Reader: strings.NewReader("line\n")}
		read := testSourceRead()
		session, err := sessions.session(ctx, read, func(context.Context, bool) (io.ReadCloser, error) { return source, nil })
		if err != nil {
			t.Fatal(err)
		}
		if _, err = session.page(ctx, read, nil); err != nil {
			t.Fatal(err)
		}
		<-time.After(time.Minute)
		synctest.Wait()
		if active != 0 || source.closed != 1 || len(sessions.entries) != 0 {
			t.Fatal("expired cursor retained source", active, source.closed, len(sessions.entries))
		}
	})
}

func TestSourceCloseJoinsABlockedRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		active := 0
		ctx := apicontract.WithNativeLogReservation(t.Context(), func() (func(), error) { active++; return func() { active-- }, nil })
		source, writer := io.Pipe()
		defer writer.Close()
		read := testSourceRead()
		read.run.ID = "run"
		session, err := sessions.session(ctx, read, func(context.Context, bool) (io.ReadCloser, error) { return source, nil })
		if err != nil {
			t.Fatal(err)
		}
		if _, err = session.page(ctx, read, nil); err != nil {
			t.Fatal(err)
		}
		if active != 1 {
			t.Fatal("pending read lost its reservation", active)
		}
		sessions.closeRun("run")
		synctest.Wait()
		if active != 0 || len(sessions.entries) != 0 {
			t.Fatal("cursor close leaked pending read", active, len(sessions.entries))
		}
	})
}

func TestSourceCursorCapacityIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		active := 0
		ctx := apicontract.WithNativeLogReservation(t.Context(), func() (func(), error) { active++; return func() { active-- }, nil })
		open := func(context.Context, bool) (io.ReadCloser, error) {
			return &ownedSource{Reader: strings.NewReader("")}, nil
		}
		for i := range 64 {
			read := testSourceRead()
			read.args.ReaderIdentity = fmt.Sprintf("reader-%d", i/8)
			if _, err := sessions.session(ctx, read, open); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := sessions.session(ctx, testSourceRead(), open); err == nil || publicerr.Classify(err).Code() != publicerr.Unavailable || active != 64 {
			t.Fatal("unbounded native cursors", err, active)
		}
		sessions.closeRun("")
		if active != 0 {
			t.Fatal("shutdown leaked native reservations", active)
		}
	})
}

func TestSourceCursorReadsEachPrefixByteOnce(t *testing.T) {
	f := newRunningTailFixture(t)
	prefix := strings.Repeat("x\n", int(runlog.MaxScanBytes))
	f.pods.text = prefix + "new\n"
	q := apicontract.RunLogsArgs{ID: f.run.ID, NodeID: f.entry.NodeID, Container: f.entry.Container, SourceOffset: new(int64(len(prefix)))}
	var output strings.Builder
	for range 40 {
		before := f.pods.readBytes
		page, err := f.reader.Read(liveLogContext(t), f.run, q)
		if err != nil {
			t.Fatal(err)
		}
		if f.pods.readBytes-before > runlog.MaxScanBytes {
			t.Fatal("source poll exceeded physical I/O bound", f.pods.readBytes-before)
		}
		output.WriteString(page.Content)
		q.SourceUID, q.SourceGeneration, q.SourceOffset = page.Meta.SourceUID, new(page.Meta.FollowGeneration), new(page.Meta.SourceOffset)
		if output.Len() > 0 {
			break
		}
	}
	if output.String() != "new\n" || f.pods.Opens != 1 || f.pods.readBytes != int64(len(f.pods.text)) {
		t.Fatal("source re-read prefix or lost output", output.Len(), f.pods.Opens, f.pods.readBytes)
	}
	before := f.pods.readBytes
	if page, err := f.reader.Read(liveLogContext(t), f.run, q); err != nil || page.Content != "" || f.pods.readBytes != before || f.pods.Opens != 1 {
		t.Fatal("empty poll reopened or re-read source", page, err, f.pods.Opens, f.pods.readBytes-before)
	}
}

func TestSourceEOFReconnectValidatesPrefixAndContinues(t *testing.T) {
	for _, rotated := range []bool{false, true} {
		t.Run(map[bool]string{false: "append", true: "same length rotation"}[rotated], func(t *testing.T) { checkSourceEOFReconnect(t, rotated) })
	}
}

func checkSourceEOFReconnect(t *testing.T, rotated bool) {
	t.Helper()
	var sessions sourceSessions
	defer sessions.closeRun("")
	ctx := apicontract.WithNativeLogReservation(t.Context(), func() (func(), error) { return func() {}, nil })
	text := "old complete line\n"
	opens := 0
	open := func(context.Context, bool) (io.ReadCloser, error) {
		opens++
		return io.NopCloser(strings.NewReader(text)), nil
	}
	read := testSourceRead()
	session, err := sessions.session(ctx, read, open)
	if err != nil {
		t.Fatal(err)
	}
	first, err := session.page(ctx, read, open)
	if err != nil || first.Content != text {
		t.Fatal(first, err)
	}
	read.args.SourceUID, read.args.SourceOffset, read.args.SourceGeneration = first.Meta.SourceUID, new(first.Meta.SourceOffset), new(first.Meta.FollowGeneration)
	want := "next\n"
	if rotated {
		text = "a new complete source line\n"
		want = text
	} else {
		text += want
	}
	read.entry.SourceBytes = int64(len(text))
	page, err := session.page(ctx, read, open)
	if rotated {
		if err == nil || publicerr.Classify(err).Code() != publicerr.Conflict {
			t.Fatal("rotated source crossed cursor", page, err)
		}
		read.args.SourceOffset, read.args.SourceGeneration = new(int64(0)), nil
		page, err = session.page(ctx, read, open)
	}
	if err != nil || page.Content != want {
		t.Fatal("EOF continuation lost or replayed bytes", page, err, opens)
	}
	read.args.SourceOffset, read.args.SourceGeneration = new(page.Meta.SourceOffset), new(page.Meta.FollowGeneration)
	if rotated {
		read.entry.SourceGeneration = 1
	}
	assertSourceCursorStopped(t, session, read, open)
}

func assertSourceCursorStopped(t *testing.T, session *sourceSession, read sourceRead, open func(context.Context, bool) (io.ReadCloser, error)) {
	t.Helper()

	read.args.SourceStopped = true
	last, err := session.page(liveLogContext(t), read, open)
	if err != nil || last.Content != "" || last.Meta.Follow {
		t.Fatal("captured rotation replayed output", last, err)
	}
}

func TestRunLogsSelectorsCloseCursorWithoutOffset(t *testing.T) {
	for _, tool := range []string{"id", "sha"} {
		t.Run(tool, func(t *testing.T) {
			f, _, _ := heldLogReader(t)
			server := liveLogAPI(t, f.svc.Bindings())
			q := apicontract.RunLogsArgs{ID: f.run.ID, NodeID: "node", Container: "main", SourceOffset: new(int64(0))}
			var first apicontract.LogResult
			if err := json.Unmarshal(heldStatusTool(t, server, "run_logs", q), &first); err != nil {
				t.Fatal(err)
			}
			if len(f.owner.sources.entries) != 1 {
				t.Fatal("fixture did not create source cursor")
			}
			var args any = apicontract.RunLogsArgs{ID: f.run.ID, NodeID: "node", Container: "main", SourceUID: first.Meta.SourceUID, SourceClose: true}
			if tool == "sha" {
				args = apicontract.RunLogsArgs{SHA: *f.run.CommitSHA, Repo: f.run.Repo, NodeID: "node", Container: "main", SourceUID: first.Meta.SourceUID, SourceClose: true}
			}
			heldStatusTool(t, server, "run_logs", args)
			if len(f.owner.sources.entries) != 0 {
				t.Fatal("MCP close did not reach cursor owner", tool)
			}
		})
	}
}

func TestFinalSourceReadHasABoundedLifetime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		source, writer := io.Pipe()
		defer writer.Close()
		active := 0
		ctx := apicontract.WithNativeLogReservation(t.Context(), func() (func(), error) { active++; return func() { active-- }, nil })
		read := testSourceRead()
		read.args.SourceStopped = true
		session, err := sessions.session(ctx, read, func(context.Context, bool) (io.ReadCloser, error) { return source, nil })
		if err != nil {
			t.Fatal(err)
		}
		for range 60 {
			_, err = session.page(ctx, read, nil)
			if err != nil {
				break
			}
		}
		if err == nil || publicerr.Classify(err).Reason() != "Live log read timed out." {
			t.Fatal("stopped source read stayed open", err)
		}
		sessions.closeRun("")
		synctest.Wait()
		if active != 0 {
			t.Fatal("timed-out source retained its reservation", active)
		}
	})
}

type sequentialSource struct {
	body   *strings.Reader
	bytes  int64
	closed bool
}

func (s *sequentialSource) Read(p []byte) (int, error) {
	n, err := s.body.Read(p)
	s.bytes += int64(n)
	if err == io.EOF {
		return n, io.ErrNoProgress
	}
	return n, err
}
func (s *sequentialSource) Close() error { s.closed = true; return nil }

func TestSequentialSourceReadsOnlyNewBytesPerPoll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		prefix := strings.Repeat("x\n", int(runlog.MaxScanBytes))
		source := &sequentialSource{body: strings.NewReader(prefix + "new\n")}
		opens := 0
		open := func(context.Context, bool) (io.ReadCloser, error) { opens++; return source, nil }
		ctx := apicontract.WithNativeLogReservation(t.Context(), func() (func(), error) { return func() {}, nil })
		read := testSourceRead()
		read.args.SourceOffset = new(int64(len(prefix)))
		session, err := sessions.session(ctx, read, open)
		if err != nil {
			t.Fatal(err)
		}
		var output strings.Builder
		for range 40 {
			before := source.bytes
			page, err := session.page(ctx, read, open)
			if err != nil {
				t.Fatal(err)
			}
			if source.bytes-before > runlog.MaxScanBytes {
				t.Fatal("sequential I/O exceeded poll bound", source.bytes-before)
			}
			output.WriteString(page.Content)
			read.args.SourceOffset, read.args.SourceUID, read.args.SourceGeneration = new(page.Meta.SourceOffset), page.Meta.SourceUID, new(page.Meta.FollowGeneration)
			if output.Len() > 0 {
				break
			}
		}
		if output.String() != "new\n" || source.bytes != int64(len(prefix)+4) || opens != 1 {
			t.Fatal("sequential source re-read prefix", output.Len(), source.bytes, opens)
		}
		assertSequentialSourceIdle(t, session, read, source)
	})
}

func assertSequentialSourceIdle(t *testing.T, session *sourceSession, read sourceRead, source *sequentialSource) {
	t.Helper()
	before := source.bytes
	page, err := session.page(liveLogContext(t), read, nil)
	if err != nil || page.Content != "" || source.bytes != before {
		t.Fatal("empty sequential poll re-read bytes", page, err, source.bytes-before)
	}
}

func TestSourceReopenRestoresRecordBoundary(t *testing.T) {
	for _, test := range []struct {
		name, prefix, want string
	}{
		{"short fragment", "retained-part", "suffix\nnext\n"},
		{"maximum fragment", strings.Repeat("x", runlog.MaxRecordBytes), "suffix\nnext\n"},
		{"omitted fragment", strings.Repeat("x", runlog.MaxRecordBytes+1), "next\n"},
		{"multiple windows", strings.Repeat("x", sourceBufferBytes*2+1), "next\n"},
		{"completed omitted record", strings.Repeat("x", runlog.MaxRecordBytes+1) + "\n", "suffix\nnext\n"},
		{"short after omitted record", strings.Repeat("x", runlog.MaxRecordBytes+1) + "\nshort", "suffix\nnext\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var sessions sourceSessions
			defer sessions.closeRun("")
			read := testSourceRead()
			read.args.SourceOffset = new(int64(len(test.prefix)))
			read.args.SourceStopped = true
			open := func(context.Context, bool) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader(test.prefix + "suffix\nnext\n")), nil
			}
			session, err := sessions.session(liveLogContext(t), read, open)
			if err != nil {
				t.Fatal(err)
			}
			var output strings.Builder
			for range 4 {
				page, err := session.page(liveLogContext(t), read, open)
				if err != nil {
					t.Fatal(err)
				}
				output.WriteString(page.Content)
				read.args.SourceOffset = new(page.Meta.SourceOffset)
				if !page.Meta.HasMore {
					break
				}
			}
			if output.String() != test.want {
				t.Fatalf("resumed record: got %q, want %q", output.String(), test.want)
			}
		})
	}
}
