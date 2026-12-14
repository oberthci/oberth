package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/restartretry"
)

const reconnectWindow = 75 * time.Second

const reconnectNotice = "Server is not answering; trying again for up to 75 s."

type withoutReconnectKey struct{}

// WithoutReconnect leaves connection refusal to maintenance's own readiness loop.
func WithoutReconnect(ctx context.Context) context.Context {
	return context.WithValue(ctx, withoutReconnectKey{}, true)
}

func (c *Client) reconnect(req *http.Request) (*http.Response, error) {
	if req.Context().Value(withoutReconnectKey{}) == true {
		return c.http.Do(req)
	}
	started := c.now()
	feedback := reconnectFeedback{started: started}
	defer func() { feedback.notice.Stop() }()
	for {
		var attempt connectionState
		left := reconnectWindow - c.now().Sub(started)
		response, err := c.connectionAttempt(req, &attempt, left, feedback.notice)
		if response != nil || !attempt.unsent(req, err) {
			return response, err
		}
		left = reconnectWindow - c.now().Sub(started)
		if left <= 0 {
			return nil, unsentDialError(err)
		}
		if !replayableBody(req) {
			return nil, err
		}
		if feedback.notice == nil {
			feedback.notice = restartretry.NewNotice(max(2*time.Second-c.now().Sub(started), 0), c.diagnostic, reconnectNotice)
		}
		if waitErr := c.waitReconnect(req.Context(), left, &feedback); waitErr != nil {
			return nil, &net.OpError{Op: "dial", Err: waitErr}
		}
		if c.now().Sub(started) >= reconnectWindow {
			return nil, unsentDialError(err)
		}
		if replayErr := replayBody(req); replayErr != nil {
			return nil, replayErr
		}
	}
}

func unsentDialError(err error) error {
	if failedInitialDial(err) {
		return err
	}
	return &net.OpError{Op: "dial", Err: err}
}

type connectBudgetKey struct{}
type connectionStateKey struct{}

// Bound only TCP establishment, preserving long polls and response streams.
func boundConnect(rt http.RoundTripper) http.RoundTripper {
	native, ok := rt.(*http.Transport)
	if !ok {
		return rt
	}
	bounded := native.Clone()
	sendOnce(bounded)
	dial := bounded.DialContext
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	bounded.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if left, ok := ctx.Value(connectBudgetKey{}).(time.Duration); ok {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, left)
			defer cancel()
		}
		conn, err := dial(ctx, network, address)
		if state, _ := ctx.Value(connectionStateKey{}).(*connectionState); err == nil && state != nil {
			conn = &receivedConn{Conn: conn, received: &state.received}
		}
		return conn, err
	}
	return bounded
}

// Go's HTTP/2 client repeats a fully sent request after some stream resets,
// inside one Do call. HTTP/1.1 repeats a POST only when no byte was written.
func sendOnce(t *http.Transport) {
	t.Protocols = new(http.Protocols)
	t.Protocols.SetHTTP1(true)
	t.ForceAttemptHTTP2 = false
	t.TLSNextProto = nil
	if t.TLSClientConfig != nil {
		t.TLSClientConfig.NextProtos = []string{"http/1.1"}
	}
}

func reconnectTimeout(ctx context.Context, d apicontract.Definition, input json.RawMessage) time.Duration {
	timeout := callTimeout(d, input)
	if ctx.Value(withoutReconnectKey{}) == true {
		return timeout
	}
	return max(timeout, reconnectWindow)
}

type reconnectFeedback struct {
	started time.Time
	notice  *restartretry.Notice
}

func (c *Client) waitReconnect(ctx context.Context, left time.Duration, f *reconnectFeedback) error {
	delay := min(time.Second, left)
	if untilNotice := 2*time.Second - c.now().Sub(f.started); untilNotice > 0 {
		delay = min(delay, untilNotice)
	}
	if err := c.wait(ctx, delay); err != nil {
		return err
	}
	if c.now().Sub(f.started) >= 2*time.Second {
		if err := f.notice.Show(); err != nil {
			return err
		}
	}
	return ctx.Err()
}
func replayBody(req *http.Request) error {
	if req.Body == nil || req.Body == http.NoBody {
		return nil
	}
	body, err := req.GetBody()
	if err != nil {
		return err
	}
	req.Body = body
	return nil
}

func replayableBody(req *http.Request) bool {
	return req.Body == nil || req.Body == http.NoBody || req.GetBody != nil
}

// Maintenance retains its original transport deadline, including after a lost read.
func readReconnectContext(parent, current context.Context, stopCurrent context.CancelFunc, left time.Duration) (context.Context, context.CancelFunc) {
	if parent.Value(withoutReconnectKey{}) == true {
		return current, func() {}
	}
	stopCurrent()
	return context.WithTimeout(parent, max(left, reconnectWindow))
}

// connectionState keeps retries before HTTP acquisition. A closed handshake
// additionally requires a known read; refused dials and stalls retain their scope.
type connectionState struct {
	connected, handshaking atomic.Bool
	received               atomic.Int64
	stalled                bool
}

func (s *connectionState) unsent(req *http.Request, err error) bool {
	if s.connected.Load() {
		return false
	}
	return s.stalled || restartretry.RefusedDial(err) || s.handshaking.Load() && s.received.Load() == 0 && reconnectRead(req) && restartretry.Transient(err)
}

type receivedConn struct {
	net.Conn
	received *atomic.Int64
}

func (c *receivedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.received.Add(int64(n))
	}
	return n, err
}

func reconnectRead(req *http.Request) bool {
	switch req.Header.Get("Mcp-Method") {
	case "tasks/get":
		return true
	case "tools/call":
		name, valid := apicontract.DecodeMCPHeader(req.Header.Get("Mcp-Name"))
		d, known := toolDefinition(name)
		return valid && known && !d.Mutation
	}
	return false
}

// Trace connection acquisition so an error cannot authorize replay after HTTP.
// A connected request is never tried again, so its notice ends there too.
func (c *Client) connectionAttempt(req *http.Request, state *connectionState, left time.Duration, notice *restartretry.Notice) (*http.Response, error) {
	ctx, cancel := context.WithCancel(req.Context())
	ctx = context.WithValue(ctx, connectBudgetKey{}, left)
	ctx = context.WithValue(ctx, connectionStateKey{}, state)
	var expired atomic.Bool
	var timer *time.Timer
	if _, native := c.http.Transport.(*http.Transport); native {
		timer = time.AfterFunc(left, func() {
			if !state.connected.Load() {
				expired.Store(true)
				cancel()
			}
		})
	}
	stop := func() {
		if timer != nil {
			timer.Stop()
		}
	}
	trace := &httptrace.ClientTrace{
		GotConn:           func(httptrace.GotConnInfo) { state.connected.Store(true); stop(); notice.Stop() },
		TLSHandshakeStart: func() { state.handshaking.Store(true) },
	}
	response, err := c.http.Do(req.WithContext(httptrace.WithClientTrace(ctx, trace)))
	stop()
	if err == nil {
		response.Body = &connectionBody{ReadCloser: response.Body, cancel: cancel}
		return response, nil
	}
	cancel()
	if state.connected.Load() {
		return response, err
	}
	state.stalled = state.handshaking.Load() && !expired.Load() && req.Context().Err() == nil && handshakeTimeout(err)
	return response, connectionError(req.Context(), err, expired.Load(), state.handshaking.Load())
}

func handshakeTimeout(err error) bool {
	var timeout net.Error
	return errors.As(err, &timeout) && timeout.Timeout() && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded)
}
func connectionError(parent context.Context, err error, expired, handshaking bool) error {
	if expired {
		return &net.OpError{Op: "dial", Err: context.DeadlineExceeded}
	}
	if handshaking && parent.Err() != nil {
		return &net.OpError{Op: "dial", Err: parent.Err()}
	}
	if handshaking && handshakeTimeout(err) {
		return &net.OpError{Op: "dial", Err: err}
	}
	return err
}

type connectionBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *connectionBody) Close() error { defer b.cancel(); return b.ReadCloser.Close() }
