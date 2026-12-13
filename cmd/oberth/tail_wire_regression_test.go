package main

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/runlog"
	core "k8s.io/api/core/v1"
)

// Wire requests also run unchanged on releases predating typed source cursors.
func TestSourceWireCaptureBeforeFirstPageKeepsFragment(t *testing.T) {
	reader, run, pods, entry := liveServerLogReader(t)
	prefix := "retained-part"
	if err := reader.owner.c.logs.Assist(t.Context(), run.ID, entry, runlog.AssistCapture{Sequence: 1, Source: io.NopCloser(strings.NewReader(prefix)), Banner: "##### Oberth assist cycle\n"}); err != nil {
		t.Fatal(err)
	}
	reservation, err := reader.owner.c.logs.Reserve(t.Context(), run.ID, entry)
	if err != nil {
		t.Fatal(err)
	}
	if err = reservation.Capture(t.Context(), runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader(prefix + " completion\n"))}); err != nil {
		t.Fatal(err)
	}
	server := wireSourceAPI(t, reader, run.ID)
	page := sourceWireRead(t, server, map[string]any{"id": run.ID, "node_id": entry.NodeID, "container": entry.Container, "source_offset": len(prefix)})
	if page.Content != " completion\n" || pods.Opens != 0 {
		t.Fatal("first archived page lost retained continuation", page, pods.Opens)
	}
}

func TestSourceWireRotationKeepsBufferedLine(t *testing.T) {
	reader, run, pods, entry := liveServerLogReader(t)
	pods.Object.Status.ContainerStatuses[0].Ready = false
	pods.text = "first\nsecond\n"
	server := wireSourceAPI(t, reader, run.ID)
	q := map[string]any{"id": run.ID, "node_id": entry.NodeID, "container": entry.Container, "source_offset": 0, "limit": 1}
	first := sourceWireRead(t, server, q)
	if first.Content != "first\n" {
		t.Fatal("first bounded page", first)
	}
	for i, text := range []string{pods.text, "replacement\n"} {
		pods.text = text
		if err := reader.owner.c.logs.Assist(t.Context(), run.ID, entry, runlog.AssistCapture{Sequence: int64(i + 1), Source: io.NopCloser(strings.NewReader(text)), Banner: "##### Oberth assist cycle\n"}); err != nil {
			t.Fatal(err)
		}
	}
	q["source_uid"], q["source_offset"], q["source_generation"] = first.Meta.SourceUID, first.Meta.SourceOffset, first.Meta.FollowGeneration
	second := sourceWireRead(t, server, q)
	if second.Content != "second\n" || !second.Meta.HasMore {
		t.Fatal("rotation lost buffered old line", second)
	}
}

func TestSourceWireEOFIdlePollReopensAtCursor(t *testing.T) {
	f, pods, _ := heldLogReader(t)
	pods.Object.Status.ContainerStatuses[0].Ready = false
	prefix := strings.Repeat("old\n", 20000)
	pods.text = prefix
	transport := &eofLogPods{heldReadPods: pods}
	f.config.Pods = transport
	f.owner.native = argojob.New(f.config)
	gets := 0
	pods.GetFunc = func() (*core.Pod, error) { gets++; return pods.Object.DeepCopy(), nil }
	synctest.Test(t, func(t *testing.T) {
		server := wireSourceAPI(t, serverLogs{f.owner}, f.run.ID)
		defer f.owner.sources.closeRun("")
		q := map[string]any{"id": f.run.ID, "node_id": "node", "container": "main", "source_offset": 0}
		first := sourceWireRead(t, server, q)
		if first.Content != prefix {
			t.Fatal("live prefix missing", len(first.Content))
		}
		q["source_uid"], q["source_offset"], q["source_generation"] = first.Meta.SourceUID, first.Meta.SourceOffset, first.Meta.FollowGeneration
		for range 2 {
			<-time.After(time.Second)
			beforeGets, beforeOpens, beforeBytes := gets, transport.opens, transport.bytes
			payload, refused := heldStatusToolReply(t, server, "run_logs", q)
			var page apicontract.LogResult
			if refused || json.Unmarshal(payload, &page) != nil {
				t.Fatal("ended transport did not return an empty following page", string(payload))
			}
			assertEmptySourcePoll(t, page, apicontract.RunLogsArgs{SourceUID: first.Meta.SourceUID, SourceOffset: new(first.Meta.SourceOffset), SourceGeneration: new(first.Meta.FollowGeneration)})
			if gets != beforeGets+2 || transport.opens != beforeOpens+1 || transport.bytes != beforeBytes+len(prefix) {
				t.Fatal("EOF polling did not reopen once", string(payload), gets-beforeGets, transport.opens-beforeOpens, transport.bytes-beforeBytes)
			}
		}
	})
}

func wireSourceAPI(t *testing.T, reader serverLogs, id string) *api.Server {
	t.Helper()
	b := fake.Bindings()
	b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(ctx context.Context) (apicontract.LogResult, error) {
			run, err := reader.owner.c.store.Run(ctx, id)
			if err != nil {
				return apicontract.LogResult{}, err
			}
			return reader.Read(ctx, run, q)
		}, nil
	})
	return liveLogAPI(t, b)
}

type sourceWirePage struct {
	Content string `json:"content"`
	Meta    struct {
		SourceUID        string `json:"source_uid"`
		SourceOffset     int64  `json:"source_offset"`
		FollowGeneration int64  `json:"follow_generation"`
		HasMore          bool   `json:"has_more"`
	} `json:"meta"`
}

func sourceWireRead(t *testing.T, server *api.Server, args map[string]any) sourceWirePage {
	t.Helper()
	var page sourceWirePage
	if err := json.Unmarshal(heldStatusTool(t, server, "run_logs", args), &page); err != nil {
		t.Fatal(err)
	}
	return page
}

type countedEOFSource struct {
	Reader *strings.Reader
	count  *int
}

func (r *countedEOFSource) Read(p []byte) (int, error) {
	n, e := r.Reader.Read(p)
	*r.count += n
	return n, e
}
func (r *countedEOFSource) Close() error { return nil }

type eofLogPods struct {
	*heldReadPods
	opens, bytes int
}

func (p *eofLogPods) Logs(context.Context, string, core.PodLogOptions) (io.ReadCloser, error) {
	p.opens++
	return &countedEOFSource{Reader: strings.NewReader(p.text), count: &p.bytes}, nil
}
