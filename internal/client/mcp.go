package client

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/restartretry"
)

// Config injects time, waiting and an optional HTTP transport for deterministic tests.
// The client uses its own HTTP/1.1 copy of a native transport.
type Config struct {
	// IssueAccount is declared by the user, masked before any network request.
	IssueAccount string
	Diagnostic   io.Writer
	Options      Options
	Transport    http.RoundTripper
	Now          func() time.Time
	Wait         func(context.Context, time.Duration) error
}

type Client struct {
	channelIdentity     func() error
	eventSessionUsed    atomic.Bool
	eventSession        string
	leaseSession        string
	bookAgent           bool
	bridgeAgent         string
	bridgeLeases        bridgeLeases
	bookingIssue        int64
	issueAccount        string
	diagnostic          io.Writer
	http                *http.Client
	endpoint, tokenFile string
	now                 func() time.Time
	wait                func(context.Context, time.Duration) error
	certificate         string
	keyFile             string
	identityMu          sync.Mutex
	identityDigest      [32]byte
	// renewProfile names the bridge profile whose expiring certificate is announced daily.
	renewProfile string
	expiryNoted  time.Time
	// expiryPending is that reminder until a bridge tool answer carries it to the agent.
	expiryPending string
}

func New(cfg Config) (*Client, error) {
	if err := validateAddress(cfg.Options.URL); err != nil {
		return nil, err
	}
	rt := cfg.Transport
	if rt == nil {
		var err error
		rt, err = transport(cfg.Options)
		if err != nil {
			return nil, err
		}
	}
	rt = boundConnect(rt)
	h := &http.Client{Transport: rt, CheckRedirect: func(*http.Request, []*http.Request) error { return failure("redirect", nil) }}
	u, _ := apicontract.ParseServerAddress(cfg.Options.URL)
	endpoint := u.String()
	certificate := ""
	if native, ok := rt.(*http.Transport); ok && native.TLSClientConfig != nil && native.TLSClientConfig.GetClientCertificate != nil {
		certificate = cfg.Options.ClientCert
	}
	if cfg.Diagnostic == nil {
		cfg.Diagnostic = io.Discard
	}
	account, err := MaskIssueAccount(cfg.IssueAccount)
	if err != nil {
		return nil, err
	}
	return &Client{eventSession: rand.Text(), issueAccount: account, diagnostic: &diagnosticWriter{out: cfg.Diagnostic}, http: h, endpoint: endpoint, tokenFile: cfg.Options.TokenFile, now: cfg.Time, wait: cfg.WaitFor, certificate: certificate, keyFile: cfg.Options.ClientKey}, nil
}

// Close ends a standalone watch session and releases idle connections.
//
//nolint:contextcheck,nolintlint // Cleanup has its own two-second context; contextcheck consumes this marker.
func (c *Client) Close() {
	if c.eventSessionUsed.Swap(false) && c.leaseSession == "" {
		req := c.eventTaskRequest(apicontract.SessionEndMethod, nil)
		req.ID = nil
		c.endSession(context.Background(), req)
	}
	c.http.CloseIdleConnections()
}

// endLease sends one close notice after the bridge has joined its requests.
func (c *Client) endLease(ctx context.Context) {
	if c.bookAgent && c.bridgeLeases.get("").token == "" {
		return
	}
	params, _ := apicontract.WithClientMetadata(nil)
	c.endSession(ctx, rpcRequest{JSONRPC: "2.0", Method: apicontract.SessionEndMethod, Params: params})
}

func (c *Client) endSession(ctx context.Context, req rpcRequest) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	raw, _ := json.Marshal(req)
	if resp, err := c.send(ctx, http.MethodPost, raw, nil); err == nil {
		_ = resp.Body.Close()
	}
}

// Call returns the original tool payload and whether the server refused it.
// A safe read can reconnect only within this call's original deadline and outage window.
func (c *Client) Call(ctx context.Context, d apicontract.Definition, input json.RawMessage) (json.RawMessage, bool, error) {
	data, refused, restarting, err := c.call(ctx, d, input, rpcExchange{request: rpcRequest{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call"}})
	// Only the channel owns observation beyond this call's retry allowance.
	if restarting && c.channelIdentity != nil {
		return nil, false, channelRestartFailure(data, refused)
	}
	if refused {
		var wire struct{ Error *struct{ Code int } }
		if json.Unmarshal(data, &wire) == nil && wire.Error != nil && wire.Error.Code >= -32022 && wire.Error.Code <= -32020 {
			return nil, false, failure("protocol", nil)
		}
	}
	if err != nil || refused {
		return data, refused, err
	}
	if kind, err := apicontract.ResultTypeForID(data, json.RawMessage("1")); err != nil || kind != "complete" {
		return nil, false, failure("interaction", err)
	}

	value, refused, _, err := apicontract.ToolPayload(data)
	return value, refused, err
}

// call also reports an explicit handover reply that exhausted its retry budget.
func (c *Client) call(ctx context.Context, d apicontract.Definition, input json.RawMessage, wire rpcExchange) (json.RawMessage, bool, bool, error) {
	parent := ctx
	timeout := reconnectTimeout(ctx, d, input)
	// The transport allowance belongs to this call, not an earlier parent deadline.
	pollDeadline := c.now().Add(timeout)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var budget *restartretry.Budget
	var feedback readFeedback
	for {
		if err := ctx.Err(); err != nil {
			return nil, false, false, feedback.beforeSendFailure(d, err)
		}
		input = remainingInput(d, input, pollDeadline.Sub(c.now()))
		data, refused, retry, err := c.attempt(ctx, d, input, wire)
		if budget != nil && err != nil {
			retry = retryRequest(err)
		}
		if !retry || d.Mutation {
			return data, refused, false, feedback.failure(d, err)
		}
		feedback.lost = feedback.lost || (err != nil && retryRequest(err))
		if budget == nil {
			// A late lost read must leave room for the outage. Only this first
			// safe retry renews the transport allowance; the caller still caps it.
			next, stop := readReconnectContext(parent, ctx, cancel, pollDeadline.Sub(c.now()))
			defer stop()
			ctx = next
			deadline, _ := ctx.Deadline()
			feedback.since = c.now()
			b := restartretry.New(c.now(), deadline)
			budget = &b
		}
		delay, ok := budget.Next(c.now())
		if !ok {
			return data, refused, err == nil, feedback.failure(d, err)
		}
		if err = c.retryWait(ctx, delay, &feedback); err != nil {
			return nil, false, false, feedback.failure(d, err)
		}
	}
}

func callTimeout(d apicontract.Definition, input json.RawMessage) time.Duration {
	seconds := 0
	if d.InputType != nil {
		_, seconds = apicontract.TimeoutSeconds(d, input)
	}
	return max(time.Minute, d.Deadline+30*time.Second, time.Duration(seconds)*time.Second+30*time.Second)
}

func remainingInput(d apicontract.Definition, input json.RawMessage, left time.Duration) json.RawMessage {
	if !d.LongPoll {
		return input
	}
	name, requested := apicontract.TimeoutSeconds(d, input)
	if name == "" {
		return input
	}
	var args map[string]json.RawMessage
	if json.Unmarshal(input, &args) != nil || args == nil {
		return input
	}
	seconds := max(1, int((left-30*time.Second)/time.Second))
	if requested > 0 {
		seconds = min(seconds, requested)
	}
	args[name], _ = json.Marshal(seconds)
	data, _ := json.Marshal(args)
	return data
}

func (c *Client) attempt(ctx context.Context, d apicontract.Definition, input json.RawMessage, wire rpcExchange) (json.RawMessage, bool, bool, error) {
	input, err := c.prepareIssueInput(d.Name, input, wire)
	if err != nil {
		return nil, false, false, err
	}
	body, err := wire.toolRequest(d.Name, input)
	if err != nil {
		return nil, false, false, failure("reply", err)
	}
	resp, err := c.send(ctx, http.MethodPost, body, nil)
	if err != nil {
		retry, classified := exchangeFailure(d, resp, err)
		return nil, false, retry, classified
	}
	defer resp.Body.Close()
	data, err := apicontract.ReadReplyWithProgress(resp, apicontract.RPCReplyBytes(d.OutputBytes), wire.progress)
	if err != nil {
		return nil, false, restartretry.Transient(err), replyFailure(d, err)
	}
	if mismatchCode(data, wire.request.ID) != 0 {
		return data, true, false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return data, true, restartretry.RetryableStatus(resp.StatusCode), nil
	}
	kind, err := apicontract.ResultTypeForID(data, wire.request.ID)
	if err != nil {
		return nil, false, false, replyFailure(d, err)
	}
	if kind != "complete" {
		return data, false, false, nil
	}

	_, _, retry, err := apicontract.ToolPayloadForID(data, wire.request.ID)
	if err != nil {
		return nil, false, false, replyFailure(d, err)
	}
	return data, false, retry, nil
}
