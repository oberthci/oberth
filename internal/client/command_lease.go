package client

import (
	"context"
	"crypto/rand"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

// CommandLease follows one CLI invocation, including credential reconnects.
type CommandLease struct {
	member, agent, host, vendor string
	attempted                   atomic.Bool
}

func NewCommandLease(env func(string) string) *CommandLease {
	if env == nil {
		env = os.Getenv
	}
	host, _ := os.Hostname()
	return &CommandLease{member: rand.Text(), agent: env("OBERTH_AGENT"), host: shortIssueHost(host), vendor: model.LeaseVendor(env("OBERTH_AGENT_VENDOR"))}
}

func (l *CommandLease) headers(req *http.Request, mode string) {
	req.Header.Set(apicontract.CommandLeaseHeader, mode+" "+l.member)
	req.Header.Set(apicontract.CommandLeaseAgentHeader, l.agent)
	req.Header.Set(apicontract.CommandLeaseHostHeader, l.host)
	req.Header.Set(apicontract.CommandLeaseVendorHeader, l.vendor)
}

func commandWork(req *http.Request) bool {
	if name := req.Header.Get("Mcp-Name"); req.Header.Get("Mcp-Method") == "tools/call" && name != "" {
		return apicontract.CommandNeedsLease(name)
	}
	return req.URL.Path == "/api/secrets/put" || req.URL.Path == "/api/admin/access-allow" || strings.HasPrefix(req.URL.Path, "/api/runs/")
}

func (c *Client) sendCommandWork(req *http.Request) (*http.Response, error) {
	l := c.commandLease
	if l == nil || !commandWork(req) {
		return c.reconnect(req)
	}
	// Every request books, so a command that slept past its lease goes on.
	l.headers(req, "book")
	resp, err := c.reconnect(req)
	if err != nil || resp.Header.Get(apicontract.AgentLeaseIDHeader) != "" {
		l.attempted.Store(true)
	}
	return resp, err
}

func (c *Client) EndCommandLease(ctx context.Context) {
	l := c.commandLease
	if l == nil {
		return
	}
	if !l.attempted.Swap(false) {
		return
	}
	// An interrupted command still owns its bounded, best-effort cleanup.
	if ctx.Err() == context.Canceled {
		deadline, hasDeadline := ctx.Deadline()
		ctx = context.WithoutCancel(ctx)
		if hasDeadline {
			var stop context.CancelFunc
			ctx, stop = context.WithDeadline(ctx, deadline)
			defer stop()
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if ctx.Err() != nil {
		return
	}
	address, _ := apicontract.ParseServerAddress(c.endpoint)
	address.Path = apicontract.CommandLeaseEndPath
	req, err := http.NewRequestWithContext(WithoutReconnect(ctx), http.MethodPost, address.String(), http.NoBody)
	if err != nil {
		return
	}
	l.headers(req, "end")
	if response, err := c.authenticatedRequest(req); err == nil {
		_ = response.Body.Close()
	}
}
