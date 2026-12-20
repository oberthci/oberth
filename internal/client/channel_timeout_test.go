package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"strconv"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestChannelResumesAfterSilentReadTimeouts(t *testing.T) {
	for _, content := range []string{"text/event-stream", "application/json"} {
		t.Run(content, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { testChannelSilentRead(t, content) })
		})
	}
}

func TestChannelCancellationTakesPrecedenceOverReadTimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := &Client{wait: func(context.Context, time.Duration) error {
		t.Fatal("cancelled session entered outage backoff")
		return nil
	}}
	b := &bridge{client: c, backgroundCtx: ctx}
	err := b.channelRead(func() error {
		cancel()
		return &net.OpError{Op: "read", Err: os.ErrDeadlineExceeded}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal("channel lost cancellation", err)
	}
}

func TestMutationIsNotReplayedAfterReadTimeout(t *testing.T) {
	calls := 0
	c := testClient(t, roundTrip(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, &net.OpError{Op: "read", Err: syscall.ETIMEDOUT}
	}), nil)
	_, _, err := c.Call(t.Context(), definition(t, "run_hold_exec"), json.RawMessage(`{"id":"12345678"}`))
	if calls != 1 || !IsOutcomeUnknown(err) {
		t.Fatal("timed-out mutation lost its single-attempt guarantee", calls, err)
	}
}

func testChannelSilentRead(t *testing.T, content string) {
	t.Helper()
	now := time.Now //nolint:forbidigo // synctest supplies this clock.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	transport := &silentChannelTransport{t: t, now: now, cancel: cancel, content: content}
	cfg := bridgeProfile(t, transport)
	cfg.Channel, cfg.Config.Now, cfg.Config.Wait = true, now, nil
	remote, err := bridgeClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	b := &bridge{client: remote, config: cfg, ctx: ctx, backgroundCtx: ctx, cancel: cancel, out: &bytes.Buffer{}}
	err = b.watchChannel()
	var op *net.OpError
	if !errors.As(transport.cause, &op) || op.Op != "read" || !errors.Is(op.Err, os.ErrDeadlineExceeded) {
		t.Fatal("silent response produced the wrong error", transport.cause)
	}
	t.Logf("response body returned %T (%v), wrapping %T (%v)", op, op, op.Err, op.Err)
	if !errors.Is(err, context.Canceled) || transport.recovered.Sub(transport.started) < 12*time.Minute {
		t.Fatalf("channel stopped during the silent drop: %v", err)
	}
	notices := channelNotices(t, b)
	if len(notices) != 3 {
		t.Fatal("outage lost or duplicated events", notices)
	}
	for i, want := range []string{"21", "22", "23"} {
		if notices[i].Meta["event_id"] != want || notices[i].Meta["sequence"] != strconv.Itoa(i+1) {
			t.Fatal("outage reordered events", notices)
		}
	}
}

type silentChannelTransport struct {
	t                  *testing.T
	now                func() time.Time
	cancel             context.CancelFunc
	content            string
	started, recovered time.Time
	cause              error
}

func (s *silentChannelTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	req := readBridgeRequest(r)
	if req.Method == apicontract.SessionEndMethod {
		return protocolResponse(r, 202, nil), nil
	}
	var params struct{ Arguments apicontract.EventsWaitArgs }
	if err := json.Unmarshal(req.Params, &params); err != nil {
		s.t.Fatal(err)
	}
	q := params.Arguments
	if q.Snapshot {
		return channelTestResult(r, req, apicontract.EventResult{EventPage: model.EventPage{NextAfterID: 20}}), nil
	}
	switch *q.AfterID {
	case 20:
		s.started = s.now()
		return timeoutChannelEvents(r, req, 21), nil
	case 21:
		if s.now().Sub(s.started) < 12*time.Minute {
			return s.silentResponse(r), nil
		}
		s.recovered = s.now()
		return timeoutChannelEvents(r, req, 21, 22, 23), nil
	case 23:
		s.cancel()
		return nil, r.Context().Err()
	default:
		s.t.Fatalf("unexpected channel cursor %d", *q.AfterID)
		return nil, context.Canceled
	}
}

func (s *silentChannelTransport) silentResponse(r *http.Request) *http.Response {
	reader, writer := net.Pipe()
	s.t.Cleanup(func() { _ = writer.Close() })
	if err := reader.SetReadDeadline(s.now().Add(75 * time.Second)); err != nil {
		s.t.Fatal(err)
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {s.content}}, Body: &silentChannelBody{Conn: reader, cause: &s.cause}, Request: r}
}

type silentChannelBody struct {
	net.Conn
	cause *error
}

func (b *silentChannelBody) Read(p []byte) (int, error) {
	n, err := b.Conn.Read(p)
	*b.cause = err
	return n, err
}

func timeoutChannelEvents(r *http.Request, req rpcRequest, ids ...int64) *http.Response {
	page := model.EventPage{NextAfterID: ids[len(ids)-1]}
	for _, id := range ids {
		page.Events = append(page.Events, model.AgentEvent{ID: id, Kind: "run.finished", RunID: "invented-run"})
	}
	return channelTestResult(r, req, apicontract.EventResult{EventPage: page})
}
