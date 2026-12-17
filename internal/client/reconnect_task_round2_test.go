package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestLostTaskReplyShortBreakSlowAnswerHasNoNotice(t *testing.T) {
	for _, loss := range []time.Duration{0, 5 * time.Second, 70 * time.Second} {
		t.Run(loss.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var calls atomic.Int32
				c, _ := lostTaskClient(t, io.EOF, func(w http.ResponseWriter, _ *http.Request) {
					if calls.Add(1) == 1 {
						taskFixtureDelay(loss)
						panic(http.ErrAbortHandler)
					}
					taskFixtureDelay(9 * time.Second)
					taskReply(w)
				}, nil)
				var diagnostic bytes.Buffer
				c.diagnostic = &diagnostic
				start := c.now()
				data, err := (&bridge{client: c}).direct(t.Context(), taskFixtureRequest())
				if err != nil || len(data) == 0 || calls.Load() != 2 || c.now().Sub(start) != loss+9100*time.Millisecond {
					t.Fatalf("calls=%d elapsed=%s data=%s err=%v", calls.Load(), c.now().Sub(start), data, err)
				}
				if diagnostic.Len() != 0 {
					t.Fatalf("connected long poll announced an outage: %q", diagnostic.String())
				}
			})
		})
	}
}

func taskFixtureDelay(delay time.Duration) {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	<-timer.C
}

func taskFixtureRequest() rpcRequest {
	return rpcRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tasks/get", Params: json.RawMessage(`{"taskId":"observer"}`)}
}

func TestLostTaskReplyExpiryUsesAwayError(t *testing.T) {
	for _, mode := range []string{"refused", "connected", "dial-stall", "quiet", "parent", "same-deadline"} {
		t.Run(mode, func(t *testing.T) { synctest.Test(t, func(t *testing.T) { checkTaskExpiryError(t, mode) }) })
	}
}

func checkTaskExpiryError(t *testing.T, mode string) {
	t.Helper()
	c := taskExpiryClient(t, mode)
	ctx := t.Context()
	wantElapsed, wantReason := 80*time.Second, "Cannot reach the server."
	if mode == "quiet" {
		wantElapsed, wantReason = 75*time.Second, "Request timed out."
	}
	if mode == "parent" || mode == "same-deadline" {
		wantElapsed, wantReason = 40*time.Second, "Request timed out."
		if mode == "same-deadline" {
			wantElapsed = 80 * time.Second
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, wantElapsed)
		defer cancel()
	}
	var diagnostic bytes.Buffer
	c.diagnostic = &diagnostic
	start := c.now()
	data, err := (&bridge{client: c}).direct(ctx, taskFixtureRequest())
	var public interface{ Reason() string }
	if !errors.As(err, &public) || public.Reason() != wantReason || len(data) != 0 || c.now().Sub(start) != wantElapsed {
		t.Fatalf("elapsed=%s data=%s err=%v want=%q", c.now().Sub(start), data, err, wantReason)
	}
	wantNotice := reconnectNotice + "\n"
	if mode != "refused" && mode != "dial-stall" {
		wantNotice = ""
	}
	if diagnostic.String() != wantNotice {
		t.Fatalf("notice=%q want=%q", diagnostic.String(), wantNotice)
	}
}

func TestLostTaskReplyRecoveredRefusalIsSeparateOutage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		c, _ := lostTaskClient(t, io.EOF, func(http.ResponseWriter, *http.Request) { calls.Add(1); panic(http.ErrAbortHandler) }, func(elapsed time.Duration) bool {
			return elapsed < 74*time.Second || calls.Load() > 0
		})
		var diagnostic bytes.Buffer
		c.diagnostic = &diagnostic
		start := c.now()
		_, err := (&bridge{client: c}).direct(t.Context(), taskFixtureRequest())
		if err == nil || c.now().Sub(start) != 149*time.Second || calls.Load() != 1 || diagnostic.String() != reconnectNotice+"\n"+reconnectNotice+"\n" {
			t.Fatalf("elapsed=%s calls=%d notice=%q err=%v", c.now().Sub(start), calls.Load(), diagnostic.String(), err)
		}
	})
}

func taskExpiryClient(t *testing.T, mode string) *Client {
	t.Helper()
	var calls atomic.Int32
	c, _ := lostTaskClient(t, io.EOF, taskExpiryHandler(mode, &calls), func(time.Duration) bool { return mode == "refused" && calls.Load() > 0 })
	if mode == "dial-stall" {
		native := c.http.Transport.(*http.Transport)
		dial := native.DialContext
		native.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			if calls.Load() > 0 {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return dial(ctx, network, address)
		}
	}

	return c
}

func taskExpiryHandler(mode string, calls *atomic.Int32) http.HandlerFunc {
	return func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		n := calls.Add(1)
		if mode != "quiet" && n == 1 {
			taskFixtureDelay(5 * time.Second)
			panic(http.ErrAbortHandler)
		}
		<-r.Context().Done()
		// Returning here lets net/http race the timeout with an empty 200 reply.
		panic(http.ErrAbortHandler)
	}
}

func TestTaskExpiryFixtureAbortsCanceledRequest(t *testing.T) {
	for _, mode := range []string{"quiet", "connected"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			calls.Store(1)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, "https://listener.test", nil)
			defer func() {
				if got, ok := recover().(error); !ok || !errors.Is(got, http.ErrAbortHandler) {
					t.Fatalf("canceled handler returned a success response: %v", got)
				}
			}()
			taskExpiryHandler(mode, &calls)(httptest.NewRecorder(), req)
		})
	}
}
