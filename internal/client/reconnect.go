package client

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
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
	for {
		var connected atomic.Bool
		left := reconnectWindow - c.now().Sub(started)
		response, err, retryTLS := c.connectionAttempt(req, &connected, left)
		if response != nil || connected.Load() || !retryTLS && !restartretry.RefusedDial(err) {
			return response, err
		}
		left = reconnectWindow - c.now().Sub(started)
		if left <= 0 {
			return nil, err
		}
		if !replayableBody(req) {
			return nil, err
		}
		if waitErr := c.waitReconnect(req.Context(), left, &feedback); waitErr != nil {
			return nil, &net.OpError{Op: "dial", Err: waitErr}
		}
		if c.now().Sub(started) >= reconnectWindow {
			return nil, err
		}
		if replayErr := replayBody(req); replayErr != nil {
			return nil, replayErr
		}
	}
}

type connectBudgetKey struct{}

// Bound only TCP establishment, preserving long polls and response streams.
func boundConnect(rt http.RoundTripper) http.RoundTripper {
	native, ok := rt.(*http.Transport)
	if !ok {
		return rt
	}
	bounded := native.Clone()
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
		return dial(ctx, network, address)
	}
	return bounded
}

func reconnectTimeout(ctx context.Context, d apicontract.Definition, input json.RawMessage) time.Duration {
	timeout := callTimeout(d, input)
	if ctx.Value(withoutReconnectKey{}) == true {
		return timeout
	}
	return max(timeout, reconnectWindow)
}

type reconnectFeedback struct {
	started   time.Time
	announced bool
}

func (c *Client) waitReconnect(ctx context.Context, left time.Duration, f *reconnectFeedback) error {
	delay := min(time.Second, left)
	if !f.announced {
		delay = min(delay, max(2*time.Second-c.now().Sub(f.started), 0))
	}
	if err := c.wait(ctx, delay); err != nil {
		return err
	}
	if !f.announced && c.now().Sub(f.started) >= 2*time.Second {
		f.announced = true
		if _, err := fmt.Fprintln(c.diagnostic, reconnectNotice); err != nil {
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

// TLS timeouts are retryable only while no HTTP connection was acquired.
func (c *Client) connectionAttempt(req *http.Request, connected *atomic.Bool, left time.Duration) (*http.Response, error, bool) {
	ctx, cancel := context.WithCancel(req.Context())
	ctx = context.WithValue(ctx, connectBudgetKey{}, left)
	var expired, handshaking, timedOut atomic.Bool
	var timer *time.Timer
	if _, native := c.http.Transport.(*http.Transport); native {
		timer = time.AfterFunc(left, func() {
			if !connected.Load() {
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
		GotConn:           func(httptrace.GotConnInfo) { connected.Store(true); stop() },
		TLSHandshakeStart: func() { handshaking.Store(true) },
		TLSHandshakeDone:  func(_ tls.ConnectionState, err error) { timedOut.Store(handshakeTimeout(err)) },
	}
	response, err := c.http.Do(req.WithContext(httptrace.WithClientTrace(ctx, trace)))
	stop()
	if err == nil {
		response.Body = &connectionBody{ReadCloser: response.Body, cancel: cancel}
		return response, nil, false
	}
	cancel()
	if connected.Load() {
		return response, err, false
	}
	return response, connectionError(req.Context(), err, expired.Load(), handshaking.Load()), timedOut.Load() && !connected.Load() && req.Context().Err() == nil && !expired.Load()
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
