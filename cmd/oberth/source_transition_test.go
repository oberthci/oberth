package main

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
)

func TestSourceCaptureBeforeFirstPageKeepsOmittedRecordOmitted(t *testing.T) {
	f := newRunningTailFixture(t)
	largerRetainedSourceStore(t, f.reader, f.run.ID)
	f.pods.text = strings.Repeat("x", 70000)
	f.captureCheckpoint(t.Context(), t, 1)
	switched := false
	f.beforeRead = func(ctx context.Context, q *apicontract.RunLogsArgs) {
		if q.SourceOffset != nil && !switched {
			switched = true
			f.pods.text += "suffix\nnext\n"
			f.finish(ctx, t)
		}
	}
	f.app.config.Wait = func(context.Context, time.Duration) error { return context.DeadlineExceeded }
	code := f.app.run(t.Context(), []string{"log", f.run.ID, "build", "--tail", "--follow"})
	t.Logf("switched=%t code=%d output=%q diagnostic=%q", switched, code, f.out.String(), f.diagnostic.String())
	if !switched || code != 0 || strings.Contains(f.out.String(), "suffix\n") || strings.Count(f.out.String(), "next\n") != 1 {
		t.Fatal("first archived handoff emitted the suffix of an omitted long record")
	}
}

func TestSourceRotationDrainsAvailableOldTransport(t *testing.T) {
	f, pods, _ := heldLogReader(t)
	largerRetainedSourceStore(t, serverLogs{f.owner}, f.run.ID)
	pods.Object.Status.ContainerStatuses[0].Ready = false
	text := strings.Repeat("old\n", sourceBufferBytes/4+10)
	pods.text = text
	transport := &eofLogPods{heldReadPods: pods}
	f.config.Pods = transport
	f.owner.native = argojob.New(f.config)
	reader := serverLogs{f.owner}
	q := apicontract.RunLogsArgs{ID: f.run.ID, NodeID: "node", Container: "main", SourceOffset: new(int64(0)), Limit: new(1)}
	first, err := reader.Read(liveLogContext(t), f.run, q)
	if err != nil || first.Content != "old\n" {
		t.Fatal(first, err)
	}
	entries, err := f.owner.c.logs.Containers(t.Context(), f.run.ID)
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	entry := entries[0]
	for i, body := range []string{text, "replacement\n"} {
		pods.text = body
		if err := f.owner.c.logs.Assist(t.Context(), f.run.ID, entry, runlog.AssistCapture{Sequence: int64(i + 1), Source: io.NopCloser(strings.NewReader(body)), Banner: "##### Oberth assist cycle\n"}); err != nil {
			t.Fatal(err)
		}
	}
	q.SourceUID, q.SourceOffset, q.SourceGeneration = first.Meta.SourceUID, new(first.Meta.SourceOffset), new(first.Meta.FollowGeneration)
	q.Limit = nil
	var output strings.Builder
	output.WriteString(first.Content)
	for i := 0; i < 20; i++ {
		page, err := reader.Read(liveLogContext(t), f.run, q)
		if err != nil {
			if publicerr.Classify(err).ID != "log_source_changed" {
				t.Fatal(err)
			}
			q.SourceOffset, q.SourceGeneration = new(int64(0)), nil
			continue
		}
		output.WriteString(page.Content)
		q.SourceOffset, q.SourceGeneration = new(page.Meta.SourceOffset), new(page.Meta.FollowGeneration)
		if !page.Meta.HasMore {
			break
		}
	}
	want := text + "replacement\n"
	t.Logf("old_bytes=%d returned_old_bytes=%d lost_old_bytes=%d native_bytes_read=%d opens=%d", len(text), output.Len()-len("replacement\n"), len(want)-output.Len(), transport.bytes, transport.opens)
	if output.String() != want {
		t.Fatal("recorded rotation closed the old native transport before draining available old-source bytes")
	}
}

func largerRetainedSourceStore(t *testing.T, reader serverLogs, id string) {
	t.Helper()
	entries, err := reader.owner.c.logs.Containers(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	logs, err := runlog.Open(t.Context(), t.TempDir(), 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	reader.owner.c.logs = logs
	t.Cleanup(func() { reader.owner.sources.closeRun(""); _ = logs.Close() })
	if err := logs.Track(t.Context(), id, entries); err != nil {
		t.Fatal(err)
	}
}

func TestSourceEOFWithoutCheckpointContinues(t *testing.T) {
	f, pods, _ := heldLogReader(t)
	pods.Object.Status.ContainerStatuses[0].Ready = false
	pods.text = "first\nsecond\n"
	transport := &eofLogPods{heldReadPods: pods}
	f.config.Pods = transport
	f.owner.native = argojob.New(f.config)
	reader := serverLogs{f.owner}
	q := apicontract.RunLogsArgs{ID: f.run.ID, NodeID: "node", Container: "main", SourceOffset: new(int64(0)), Limit: new(1)}
	for _, want := range []string{"first\n", "second\n"} {
		page, err := reader.Read(liveLogContext(t), f.run, q)
		if err != nil || page.Content != want {
			t.Fatal(page, err)
		}
		q.SourceUID, q.SourceOffset, q.SourceGeneration = page.Meta.SourceUID, new(page.Meta.SourceOffset), new(page.Meta.FollowGeneration)
	}
	pods.text += "third\n"
	beforeOpens, beforeBytes := transport.opens, transport.bytes
	page, err := reader.Read(liveLogContext(t), f.run, q)
	if err != nil || page.Content != "third\n" || !page.Meta.Follow || page.Meta.SourceUID != q.SourceUID || page.Meta.FollowGeneration != *q.SourceGeneration {
		t.Fatal("ended transport did not resume at the cursor", page, err)
	}
	if transport.opens != beforeOpens+1 || transport.bytes != beforeBytes+len(pods.text) || len(f.owner.sources.entries) != 1 {
		t.Fatal("EOF continuation did not reopen once")
	}
}

func TestSourceFirstEOFWithoutProgressWaitsForRecordedStop(t *testing.T) {
	for _, test := range []struct{ name, body string }{{"empty", ""}, {"fragment", "unfinished"}} {
		t.Run(test.name, func(t *testing.T) {
			f, pods, _ := heldLogReader(t)
			pods.Object.Status.ContainerStatuses[0].Ready = false
			pods.text = test.body
			transport := &eofLogPods{heldReadPods: pods}
			f.config.Pods = transport
			f.owner.native = argojob.New(f.config)
			q := apicontract.RunLogsArgs{ID: f.run.ID, NodeID: "node", Container: "main", SourceOffset: new(int64(0))}
			page, err := (serverLogs{f.owner}).Read(liveLogContext(t), f.run, q)
			if err != nil || page.Content != "" || !page.Meta.Follow || page.Meta.SourceOffset != 0 || len(f.owner.sources.entries) != 1 {
				t.Fatal("first EOF did not wait for recorded completion", page, err)
			}
			q.SourceUID, q.SourceStopped = page.Meta.SourceUID, true
			page, err = (serverLogs{f.owner}).Read(liveLogContext(t), f.run, q)
			if err != nil || page.Content != test.body || page.Meta.Follow {
				t.Fatal("recorded completion did not flush the fragment", page, err)
			}
		})
	}
}
