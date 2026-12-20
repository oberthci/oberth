package client

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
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

func (c *Client) reconnect(req *http.Request) (response *http.Response, err error) {
	parent := req.Context()
	var recovery *taskRecovery
	if req.Header.Get("Mcp-Method") == "tasks/get" {
		identity, identityErr := c.taskIdentity()
		recovery = &taskRecovery{identity: identity, identityRead: identityErr == nil}
		ctx, cancel := context.WithTimeout(req.Context(), reconnectTimeout(req.Context(), apicontract.Definition{}, nil))
		recovery.cancel = cancel
		req = req.WithContext(ctx)
	}
	defer func() { recovery.finish(response) }()
	if req.Context().Value(withoutReconnectKey{}) == true {
		return c.http.Do(req)
	}
	return c.reconnectAttempts(parent, req, recovery)
}

func (c *Client) reconnectAttempts(ctx context.Context, req *http.Request, recovery *taskRecovery) (response *http.Response, err error) {
	started := c.now()
	feedback := reconnectFeedback{started: started}
	defer func() {
		feedback.notice.Stop()
		err = recovery.expiryFailure(ctx, feedback.started, c.now(), err)
	}()
	for {
		var attempt connectionState
		left := reconnectWindow - c.now().Sub(feedback.started)
		response, err := c.connectionAttempt(req, &attempt, left, feedback.notice)
		if !attempt.retryable(req, response, err, recovery) {
			return response, err
		}
		if attempt.connected.Load() {
			req = recovery.start(ctx, req, &feedback, c.now())
		}
		left = reconnectWindow - c.now().Sub(feedback.started)
		if left <= 0 {
			return nil, unsentDialError(err)
		}
		if !replayableBody(req) {
			return nil, err
		}
		if waitErr := c.reconnectWait(req.Context(), left, &feedback, recovery); waitErr != nil { //nolint:contextcheck // Wait under the renewed transport allowance, still derived from the host parent.
			return nil, waitErr
		}
		if c.now().Sub(feedback.started) >= reconnectWindow {
			return nil, unsentDialError(err)
		}
		if replayErr := replayBody(req); replayErr != nil {
			return nil, replayErr
		}
	}
}

func (c *Client) reconnectWait(ctx context.Context, left time.Duration, feedback *reconnectFeedback, recovery *taskRecovery) error {
	if feedback.notice == nil {
		feedback.notice = restartretry.NewNotice(max(2*time.Second-c.now().Sub(feedback.started), 0), c.diagnostic, reconnectNotice)
	}
	delay := time.Second
	if recovery != nil && recovery.budget != nil {
		var ok bool
		delay, ok = recovery.budget.Next(c.now())
		if !ok {
			delay = left
		}
	}
	if err := c.waitReconnect(ctx, left, delay, feedback); err != nil {
		return &net.OpError{Op: "dial", Err: err}
	}
	if recovery != nil && recovery.budget != nil {
		current, err := c.taskIdentity()
		if err != nil {
			return err
		}
		if current != recovery.identity {
			return failure("profile", nil)
		}
	}
	return nil
}

type taskRecovery struct {
	cancel       context.CancelFunc
	identity     [3][32]byte
	identityRead bool
	budget       *restartretry.Budget
}

func (r *taskRecovery) finish(response *http.Response) {
	if r == nil {
		return
	}
	if response == nil {
		r.cancel()
		return
	}
	response.Body = &connectionBody{ReadCloser: response.Body, cancel: r.cancel}
}

func (r *taskRecovery) start(parent context.Context, req *http.Request, feedback *reconnectFeedback, now time.Time) *http.Request {
	if r == nil || r.budget != nil {
		return req
	}
	// A recovered refusal followed by a lost answer is two outages, each capped at 75 s.
	feedback.notice.Stop()
	*feedback = reconnectFeedback{started: now}
	r.cancel()
	ctx, cancel := context.WithTimeout(parent, reconnectWindow)
	r.cancel = cancel
	budget := restartretry.New(feedback.started, feedback.started.Add(reconnectWindow))
	r.budget = &budget
	return req.WithContext(ctx)
}

func (r *taskRecovery) expiryFailure(parent context.Context, since, now time.Time, err error) error {
	if !r.active() || now.Sub(since) < reconnectWindow || !errors.Is(err, context.DeadlineExceeded) || parent.Err() != nil {
		return err
	}
	if deadline, ok := parent.Deadline(); ok && !now.Before(deadline) {
		return err
	}
	return failure("connect", err)
}

func (r *taskRecovery) active() bool { return r != nil && r.budget != nil }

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

func (c *Client) waitReconnect(ctx context.Context, left, delay time.Duration, f *reconnectFeedback) error {
	delay = min(delay, left)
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
	connected, handshaking, answered atomic.Bool
	received                         atomic.Int64
	stalled                          bool
}

func (s *connectionState) retryable(req *http.Request, response *http.Response, err error, recovery *taskRecovery) bool {
	return response == nil && (s.unsent(req, err) || recovery != nil && recovery.identityRead && s.lostTask(req, err))
}

func (s *connectionState) lostTask(req *http.Request, err error) bool {
	return req.Header.Get("Mcp-Method") == "tasks/get" && s.connected.Load() && !s.answered.Load() && restartretry.Transient(err)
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
	// A session start sends these. Discovery can also book the lease: the server
	// answered no byte of the handshake, so there is no booking to repeat.
	case "tasks/get", "server/discover", "ping", "tools/list", "skills/list", "skills/get", "resources/list", "resources/read":
		return true
	case "tools/call":
		name, valid := apicontract.DecodeMCPHeader(req.Header.Get("Mcp-Name"))
		d, known := toolDefinition(name)
		return valid && known && !d.Mutation
	}
	return false
}

// Trace acquisition and the first HTTP response byte separately from TLS reads.
func (c *Client) connectionAttempt(req *http.Request, state *connectionState, left time.Duration, notice *restartretry.Notice) (*http.Response, error) {
	if c.channelIdentity != nil {
		if err := c.channelIdentity(); err != nil {
			return nil, err
		}
	}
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
		GotConn: func(httptrace.GotConnInfo) {
			state.connected.Store(true)
			stop()
			notice.Stop()
		},
		GotFirstResponseByte: func() { state.answered.Store(true) },
		TLSHandshakeStart:    func() { state.handshaking.Store(true) },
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

// A recovery belongs to the identity that opened the host's request.
func (c *Client) taskIdentity() ([3][32]byte, error) {
	var identity [3][32]byte
	for i, path := range []string{c.tokenFile, c.certificate, c.keyFile} {
		if path == "" {
			continue
		}
		read := ReadPrivate
		if i == 1 {
			read = ReadPublic
		}
		data, err := read(path)
		if err != nil {
			return identity, err
		}
		if i == 0 {
			data = []byte(strings.TrimSpace(string(data)))
		}
		// Renewal changes the certificate, not the retained identity key.
		if i != 1 {
			identity[i] = sha256.Sum256(data)
		}
	}
	return identity, nil
}
