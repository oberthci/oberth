package client

import (
	"context"
	"encoding/json"
	"fmt"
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
		ctx := context.WithValue(req.Context(), connectBudgetKey{}, reconnectWindow-c.now().Sub(started))
		trace := &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }}
		response, err := c.http.Do(req.WithContext(httptrace.WithClientTrace(ctx, trace)))
		if response != nil || connected.Load() || !restartretry.RefusedDial(err) {
			return response, err
		}
		left := reconnectWindow - c.now().Sub(started)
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
