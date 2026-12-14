package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

// Announce a longer body, then close the connection without completing it.
func cutSSEServer(t *testing.T, prefix string, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if calls.Add(1) > 1 {
			_, _ = io.WriteString(w, "data: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"structuredContent\":{\"recovered\":true}}}\n\n")
			return
		}
		w.Header().Set("Content-Length", "4096")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, prefix)
		w.(http.Flusher).Flush()
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_ = conn.Close()
	}))
	t.Cleanup(s.Close)
	return s
}

func TestSSECutReadsRecoverAndMutationIsSentOnce(t *testing.T) {
	for _, cut := range []struct{ name, prefix string }{
		{"before-data", ""},
		{"mid-event", "data: {\"jsonrpc\":\"2.0\","},
		{"after-event", "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\"}\n\n"},
	} {
		for _, tool := range []string{"run_wait", "run_logs", "events_wait", "run_cancel"} {
			t.Run(cut.name+"/"+tool, func(t *testing.T) {
				testSSECutCall(t, tool, cut.prefix)
			})
		}
	}
}

func testSSECutCall(t *testing.T, tool, prefix string) {
	t.Helper()
	var calls atomic.Int32
	s := cutSSEServer(t, prefix, &calls)
	waits := 0
	clock := fake.NewClock()
	c, err := New(Config{Options: Options{URL: s.URL}, Transport: s.Client().Transport, Now: clock.Now,
		Wait: func(ctx context.Context, d time.Duration) error { waits++; clock.Advance(d); return ctx.Err() }})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	data, refused, err := c.Call(t.Context(), definition(t, tool), json.RawMessage(`{}`))
	if tool == "run_cancel" {
		if !IsOutcomeUnknown(err) || !strings.Contains(err.Error(), "outcome is unknown") || calls.Load() != 1 || waits != 0 {
			t.Fatalf("mutation replayed or uncertainty lost: calls=%d waits=%d err=%v", calls.Load(), waits, err)
		}
	} else if err != nil || refused || string(data) != `{"recovered":true}` || calls.Load() != 2 || waits != 1 {
		t.Fatalf("read did not recover: calls=%d waits=%d data=%s refused=%v err=%v", calls.Load(), waits, data, refused, err)
	}
}

func TestSSECutWaitCancellationStopsRecovery(t *testing.T) {
	var calls atomic.Int32
	s := cutSSEServer(t, "data: {", &calls)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	waits := 0
	c, err := New(Config{Options: Options{URL: s.URL}, Transport: s.Client().Transport,
		Wait: func(ctx context.Context, _ time.Duration) error { waits++; cancel(); return ctx.Err() }})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, _, err = c.Call(ctx, definition(t, "run_wait"), json.RawMessage(`{}`))
	if !errors.Is(err, context.Canceled) || IsOutcomeUnknown(err) || waits != 1 || calls.Load() != 1 {
		t.Fatalf("cancelled wait continued: calls=%d waits=%d err=%v", calls.Load(), waits, err)
	}
}

func TestSSECompleteMalformedReplyIsNotRetried(t *testing.T) {
	for _, wire := range []string{
		"data: {\"jsonrpc\":\"wrong\",\"id\":1,\"result\":{}}\n\n",
		"data: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":false}\n\n",
	} {
		calls := 0
		c := testClient(t, roundTrip(func(*http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(wire))}, nil
		}), nil)
		_, _, err := c.Call(t.Context(), definition(t, "run_wait"), json.RawMessage(`{}`))
		if !errors.Is(err, apicontract.ErrReply) || !strings.Contains(err.Error(), "Server reply is invalid.") || calls != 1 {
			t.Fatalf("malformed reply retried or misclassified: calls=%d err=%v", calls, err)
		}
	}
}

type sseReadError struct{}

func (sseReadError) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func cutSSEReply() *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}},
		Body: io.NopCloser(io.MultiReader(strings.NewReader("data: {"), sseReadError{}))}
}

func TestSSECutBridgeReadRecoversAndMutationIsSentOnce(t *testing.T) {
	for _, tool := range []string{"repo_list", "run_cancel"} {
		t.Run(tool, func(t *testing.T) {
			testSSECutBridgeCall(t, tool)
		})
	}
}

func testSSECutBridgeCall(t *testing.T, tool string) {
	t.Helper()
	h := server(t, fake.Bindings())
	var calls, waits atomic.Int32
	cfg := bridgeProfile(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		if req := readBridgeRequest(r); req.Method == "tools/call" && calls.Add(1) == 1 {
			return cutSSEReply(), nil
		}
		return handlerTransport(h).RoundTrip(r)
	}))
	cfg.Config.Wait = func(ctx context.Context, _ time.Duration) error { waits.Add(1); return ctx.Err() }
	p := newBridgePeer(t, cfg)
	p.discover()
	p.tool("cut", tool, map[string]any{}, nil)
	var reply struct {
		ID    string
		Error *struct{ Message string }
	}
	if err := json.Unmarshal(p.frame(), &reply); err != nil {
		t.Fatal(reply, err)
	}
	if tool == "run_cancel" {
		if reply.Error == nil || reply.Error.Message != "Reply lost; nothing was retried." || calls.Load() != 1 || waits.Load() != 0 {
			t.Fatal("bridge mutation replayed or uncertainty lost", reply.Error, calls.Load(), waits.Load())
		}
	} else if reply.Error != nil || calls.Load() != 2 || waits.Load() != 1 {
		t.Fatal("bridge read did not recover", reply.Error, calls.Load(), waits.Load())
	}
}

func TestSSECutDirectRelayAndEnrollmentStaySingleSend(t *testing.T) {
	calls := 0
	rt := roundTrip(func(*http.Request) (*http.Response, error) { calls++; return cutSSEReply(), nil })
	b := bridge{client: testClient(t, rt, nil)}
	_, err := b.direct(t.Context(), rpcRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "initialize"})
	if err == nil || calls != 1 {
		t.Fatal("direct relay replayed", calls, err)
	}
	dir := filepath.Join(t.TempDir(), "profile")
	f := newEnrollment(t, false, dir)
	f.config.Transport = rt
	_, err = Join(t.Context(), f.config, f.invitation, dir)
	if err == nil || !strings.Contains(err.Error(), "invitation status is unknown") || calls != 2 {
		t.Fatal("enrollment replayed or uncertainty lost", calls, err)
	}
}
