package client

import (
	"context"
	"crypto/rand"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

// CommandLease follows one CLI invocation, including credential reconnects.
type CommandLease struct {
	mu                          sync.Mutex
	member, agent, host, vendor string
	booked, attempted           bool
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
	l.mu.Lock()
	if l.booked {
		l.mu.Unlock()
		l.headers(req, "use")
		return c.reconnect(req)
	}
	defer l.mu.Unlock()
	l.headers(req, "book")
	resp, err := c.reconnect(req)
	l.booked = err == nil && resp.Header.Get(apicontract.AgentLeaseIDHeader) != ""
	l.attempted = l.attempted || l.booked || err != nil
	return resp, err
}

func (c *Client) ResetCommandLease() {
	if l := c.commandLease; l != nil {
		l.mu.Lock()
		l.booked = false
		l.mu.Unlock()
	}
}

func (c *Client) EndCommandLease(ctx context.Context) {
	l := c.commandLease
	if l == nil {
		return
	}
	l.mu.Lock()
	attempted := l.attempted
	l.attempted = false
	l.mu.Unlock()
	if !attempted {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	ctx = context.WithValue(ctx, withoutReconnectKey{}, true)
	address, _ := apicontract.ParseServerAddress(c.endpoint)
	address.Path = apicontract.CommandLeaseEndPath
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address.String(), nil)
	if err != nil {
		return
	}
	l.headers(req, "end")
	if response, err := c.authenticatedRequest(req); err == nil {
		_ = response.Body.Close()
	}
}
