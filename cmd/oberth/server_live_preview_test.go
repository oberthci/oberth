package main

import (
	"context"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestLivePreviewNeverEntersRetainedCursorSpace(t *testing.T) {
	reader, run, pods, entry := liveServerLogReader(t)
	ctx := liveLogContext(t)
	if err := reader.owner.c.logs.Append(ctx, run.ID, []byte(strings.Repeat("x", 999)+"\n")); err != nil {
		t.Fatal(err)
	}
	pods.text = "line one\nline two\n"
	q := apicontract.RunLogsArgs{ID: run.ID, Step: "build", Limit: new(1)}
	preview, err := reader.Read(ctx, run, q)
	if err != nil || preview.Content != "line one\n" {
		t.Fatal("preview exposed a retained cursor", preview, err)
	}
	assertLivePreview(t, preview.Meta)
	q.ByteOffset = new(int64(0))
	waiting, err := reader.Read(ctx, run, q)
	if err != nil || waiting.Content != "" || waiting.Meta.LivePreview || !waiting.Meta.Follow || pods.Opens != 1 {
		t.Fatal("cursor read opened a live preview", waiting, pods.Opens, err)
	}
	reservation, err := reader.owner.c.logs.Reserve(ctx, run.ID, entry)
	if err != nil {
		t.Fatal(err)
	}
	if err := reservation.Capture(ctx, runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader(pods.text))}); err != nil {
		t.Fatal(err)
	}
	assertCapturedCursor(t, reader, run, pods)
}

func assertLivePreview(t *testing.T, meta runlog.Meta) {
	t.Helper()
	if !meta.LivePreview || meta.HasMore || meta.NextByteOffset != 0 || len(meta.LineOffsets) != 0 {
		t.Fatal("preview exposed a retained cursor", meta)
	}
}

func assertCapturedCursor(t *testing.T, reader serverLogs, run stateport.Run, pods *liveLogPods) {
	t.Helper()
	q := apicontract.RunLogsArgs{ID: run.ID, Step: "build", Limit: new(1), ByteOffset: new(int64(0))}
	var output strings.Builder
	for range 3 {
		page, err := reader.Read(liveLogContext(t), run, q)
		if err != nil || page.Meta.LivePreview {
			t.Fatal("captured cursor read failed", page, err)
		}
		output.WriteString(page.Content)
		next := page.Meta.NextByteOffset
		q.ByteOffset = &next
	}
	if output.String() != pods.text || *q.ByteOffset != 1000+int64(len(pods.text)) || pods.Opens != 1 {
		t.Fatal("capture duplicated or skipped bytes", output.String(), q.ByteOffset, pods.Opens)
	}
}

func TestLivePreviewFailurePreservesRetainedReply(t *testing.T) {
	for _, change := range []string{"running", "running after open", "unknown", "rerunning", "source", "replaced pod", "reservation", "missing reservation"} {
		t.Run(change, func(t *testing.T) {
			reader, run, pods, _ := liveServerLogReader(t)
			ctx := liveLogContext(t)
			ctx = changeLivePreview(ctx, pods, change)
			for _, container := range []string{"", "main"} {
				q := apicontract.RunLogsArgs{ID: run.ID, Step: "build", Container: container, Raw: true}
				retained, retainedErr := reader.Read(ctx, run, q)
				q.Raw = false
				got, err := reader.Read(ctx, run, q)
				if !reflect.DeepEqual(got, retained) || publicerr.Classify(err).Code() != publicerr.Classify(retainedErr).Code() || (err == nil) != (retainedErr == nil) {
					t.Fatal("preview failure replaced retained result or error", got, err, retained, retainedErr)
				}
				if !got.Meta.Follow || got.Meta.LivePreview || got.Content != "" {
					t.Fatal("preview failure cannot follow", got, err)
				}
				if change == "running after open" && !pods.closed {
					t.Fatal("unready preview source was not closed")
				}
			}
		})
	}
}

func TestLivePreviewReservationReleasedOnSuccessAndFailure(t *testing.T) {
	reader, run, pods, _ := liveServerLogReader(t)
	reserved, released := 0, 0
	ctx := apicontract.WithNativeLogReservation(t.Context(), func() (func(), error) { reserved++; return func() { released++ }, nil })
	query := apicontract.RunLogsArgs{ID: run.ID, Step: "build"}
	if _, err := reader.Read(ctx, run, query); err != nil {
		t.Fatal(err)
	}
	pods.OnLogs = func() { pods.Object.UID = "replacement" }
	if _, err := reader.Read(ctx, run, query); err != nil {
		t.Fatal(err)
	}
	query.Raw = true
	if _, err := reader.Read(ctx, run, query); err != nil {
		t.Fatal(err)
	}
	if reserved != 2 || released != 2 {
		t.Fatal("native reservation leaked or retained read took a slot", reserved, released)
	}
}

func TestLivePreviewChecksSelectedHoldOnce(t *testing.T) {
	reader, run, pods, _ := liveServerLogReader(t)
	transport := pods.ExecFunc
	calls := 0
	pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		calls++
		if q.Pod != pods.Object.Name {
			t.Fatal("live preview probed another Pod", q.Pod)
		}
		return transport(ctx, q)
	}
	got, err := reader.Read(liveLogContext(t), run, apicontract.RunLogsArgs{ID: run.ID, Step: "build"})
	if err != nil || got.Content != pods.text || !got.Meta.LivePreview || calls != 1 {
		t.Fatal("preview repeated hold discovery", got, err, calls)
	}
}

func changeLivePreview(ctx context.Context, pods *liveLogPods, change string) context.Context {
	switch change {
	case "running":
		pods.Object.Status.ContainerStatuses[0].Ready = false
	case "running after open":
		pods.OnLogs = func() { pods.Object.Status.ContainerStatuses[0].Ready = false }
	case "unknown":
		pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return io.ErrUnexpectedEOF }
	case "rerunning":
		pods.ExecFunc = func(_ context.Context, q argojob.ExecRequest) error {
			_, err := io.WriteString(q.Err, "oberth-hold: {\"t\":\"rerunning\",\"generation\":1}\n")
			return err
		}
	case "source":
		pods.OnLogs = func() { pods.Object.UID = "replacement" }
	case "replaced pod":
		pods.Object.UID = "replacement"
	case "reservation":
		ctx = apicontract.WithNativeLogReservation(ctx, func() (func(), error) { return nil, io.ErrUnexpectedEOF })
	case "missing reservation":
		ctx = context.Background()
	}
	return ctx
}
