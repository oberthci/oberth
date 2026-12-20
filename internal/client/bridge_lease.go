package client

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/strictjson"
)

type bridgeLease struct {
	token, label string
	child        bool
}

type bridgeLeases struct {
	mu       sync.Mutex
	booking  sync.Mutex
	root     bridgeLease
	children map[string]bridgeLease
}

func (l *bridgeLeases) get(label string) bridgeLease {
	l.mu.Lock()
	defer l.mu.Unlock()
	if label == "" || label == l.root.label {
		return l.root
	}
	return l.children[label]
}

func (l *bridgeLeases) set(label string, lease bridgeLease) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if label == "" {
		l.root = lease
		l.children = nil
	} else if lease.token == "" {
		delete(l.children, label)
	} else {
		if l.children == nil {
			l.children = make(map[string]bridgeLease)
		}
		l.children[label] = lease
	}
}

// drop forgets an ended root lease, unless a call already replaced it.
func (l *bridgeLeases) drop(root bridgeLease) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.root.token == root.token {
		l.root, l.children = bridgeLease{}, nil
	}
}

// Request metadata selects a child first. A tool call can supply its agent argument.
func bridgeLeaseLabel(req rpcRequest) (string, error) {
	raw := req.Metadata().Meta[apicontract.ClientAgentMeta]
	if raw == nil && req.Method == "tools/call" {
		var params struct {
			Arguments struct{ Agent json.RawMessage }
		}
		_ = json.Unmarshal(req.Params, &params)
		raw = params.Arguments.Agent
	}
	var label string
	if raw != nil && (json.Unmarshal(raw, &label) != nil || !(model.IssueSession{Agent: label}).Valid()) {
		return "", failure("bridge_input", nil)
	}
	return label, nil
}

func (c *Client) sendBridgeRPC(ctx context.Context, req rpcRequest, headers http.Header) (*http.Response, error) {
	if req.Version() != apicontract.ProtocolVersion || !req.ValidMetadata() {
		return c.sendWire(ctx, bridgeWire{rpcRequest: req, headers: headers})
	}
	if !bridgeLeaseMethod(req) {
		return c.sendUnbookedRPC(ctx, req, headers)
	}
	label, err := bridgeLeaseLabel(req)
	if err != nil {
		return nil, err
	}
	if ctx.Value(footerPollKey{}) == true {
		return c.sendFooterRPC(ctx, req, headers)
	}
	if req.Observer() {
		// Background observations can use a lease, but cannot create one.
		lease := c.bridgeLeases.get(label)
		return c.sendWire(ctx, bridgeWire{rpcRequest: req, headers: headers, lease: lease})
	}

	if req.Method == "server/discover" && label == "" && c.bridgeLeases.get("").token == "" {
		c.bridgeLeases.booking.Lock()
		if c.bridgeLeases.get("").token == "" {
			resp, _, err := c.bookBridgeRequest(ctx, req, headers, bridgeLease{token: apicontract.AgentLeaseRegister})
			c.bridgeLeases.booking.Unlock()
			return resp, err
		}
		c.bridgeLeases.booking.Unlock()
	}
	return c.sendLeasedRPC(ctx, req, headers, label)
}

// The footer reads with the agent's lease, but never books or renews one.
func (c *Client) sendFooterRPC(ctx context.Context, req rpcRequest, headers http.Header) (*http.Response, error) {
	lease := c.bridgeLeases.get("")
	resp, err := c.sendWire(ctx, bridgeWire{rpcRequest: req, headers: headers, lease: lease})
	if err == nil && resp.StatusCode == http.StatusUnauthorized {
		c.bridgeLeases.drop(lease)
	}
	return resp, err
}

func (c *Client) sendChannelRPC(ctx context.Context, req rpcRequest, headers http.Header) (*http.Response, error) {
	if req.Method == apicontract.SessionEndMethod {
		return c.sendWire(ctx, bridgeWire{rpcRequest: req, headers: headers, lease: c.bridgeLeases.get("")})
	}
	return c.sendLeasedRPC(ctx, req, headers, "")
}

// A newer server can accept a call this bridge does not know. It books nothing,
// but the call keeps its own agent and any lease that agent already holds.
func (c *Client) sendUnbookedRPC(ctx context.Context, req rpcRequest, headers http.Header) (*http.Response, error) {
	var lease bridgeLease
	if label, err := bridgeLeaseLabel(req); err == nil {
		lease = c.bridgeLeases.get(label)
		if lease.token == "" && label != "" {
			lease = bridgeLease{label: label, child: true}
		}
	}
	resp, err := c.sendWire(ctx, bridgeWire{rpcRequest: req, headers: headers, lease: lease})
	if err != nil || resp.StatusCode != http.StatusUnauthorized || lease.token == "" {
		return resp, err
	}
	// An ended lease is refused before dispatch; only the lease is dropped.
	_ = resp.Body.Close()
	lease.token = ""
	return c.sendWire(ctx, bridgeWire{rpcRequest: req, headers: headers, lease: lease})
}

func bridgeLeaseMethod(req rpcRequest) bool {
	if req.Method == apicontract.SessionEndMethod {
		return len(req.ID) == 0
	}
	if len(req.ID) == 0 {
		return false
	}
	switch req.Method {
	case "tools/call":
		return bookableTool(req)
	case "server/discover", "ping", "tools/list", "tasks/get", "tasks/update", "tasks/cancel",
		"skills/list", "skills/get", "resources/list", "resources/read":
		return true
	default:
		return false
	}
}

func bookableTool(req rpcRequest) bool {
	var params struct {
		Name      string
		Arguments json.RawMessage
	}
	if json.Unmarshal(req.Params, &params) != nil {
		return false
	}
	d, known := toolDefinition(params.Name)
	if !known {
		return false
	}
	if len(params.Arguments) == 0 || string(params.Arguments) == "null" {
		return true
	}
	return strictjson.DecodeStrictObject(params.Arguments, d.NewInput(), d.InputBytes) == nil
}

func (c *Client) sendLeasedRPC(ctx context.Context, req rpcRequest, headers http.Header, label string) (*http.Response, error) {
	lease, err := c.ensureBridgeLease(ctx, req, label, "")
	if err != nil {
		return nil, err
	}
	resp, err := c.sendWire(ctx, bridgeWire{rpcRequest: req, headers: headers, lease: lease})
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		return resp, err
	}
	// The MCP endpoint returns 401 before dispatch. A lost or refused tool
	// reply is handled by the existing tool path and cannot trigger this replay.
	_ = resp.Body.Close()
	lease, err = c.ensureBridgeLease(ctx, req, label, lease.token)
	if err != nil {
		return nil, err
	}
	return c.sendWire(ctx, bridgeWire{rpcRequest: req, headers: headers, lease: lease})
}

func (c *Client) ensureBridgeLease(ctx context.Context, req rpcRequest, label, rejected string) (bridgeLease, error) {
	if lease := c.bridgeLeases.get(label); lease.token != "" && lease.token != rejected {
		return lease, nil
	}
	c.bridgeLeases.booking.Lock()
	defer c.bridgeLeases.booking.Unlock()
	if lease := c.bridgeLeases.get(label); lease.token != "" && lease.token != rejected {
		return lease, nil
	}
	return c.replaceBridgeLease(ctx, req, label, rejected)
}

func (c *Client) replaceBridgeLease(ctx context.Context, req rpcRequest, label, rejected string) (bridgeLease, error) {
	root := c.bridgeLeases.get("")
	if root.token == rejected {
		c.bridgeLeases.set("", bridgeLease{})
		root = bridgeLease{}
	} else if rejected != "" {
		c.bridgeLeases.set(label, bridgeLease{})
	}
	var child bridgeLease
	var err error
	for range 2 {
		if root.token == "" {
			root, _, err = c.bookBridgeLease(ctx, req, "", apicontract.AgentLeaseRegister)
			if err != nil {
				return bridgeLease{}, err
			}
		}
		if label == "" || label == root.label {
			return root, nil
		}
		var status int
		child, status, err = c.bookBridgeLease(ctx, req, label, root.token)
		if status != http.StatusUnauthorized {
			break
		}
		c.bridgeLeases.set("", bridgeLease{})
		root = bridgeLease{}
	}
	return child, err
}

func (c *Client) bookBridgeLease(ctx context.Context, source rpcRequest, label, parent string) (bridgeLease, int, error) {
	// One booking at a time: a long wait must not hold up the other agents.
	ctx, cancel := context.WithTimeout(ctx, reconnectWindow)
	defer cancel()
	meta := apicontract.ClientMetadata()
	if info := source.Metadata().Meta[apicontract.ClientInfoMeta]; info != nil {
		meta[apicontract.ClientInfoMeta] = info
	}
	params, _ := json.Marshal(apicontract.MCPParams{Meta: meta})
	req := rpcRequest{JSONRPC: "2.0", ID: json.RawMessage(`"agent-booking"`), Method: "server/discover", Params: params}
	resp, lease, err := c.bookBridgeRequest(ctx, req, nil, bridgeLease{token: parent, label: label, child: label != ""})
	if err != nil {
		return lease, 0, err
	}
	defer resp.Body.Close()
	if lease.token != "" {
		return lease, resp.StatusCode, nil
	}
	data, err := apicontract.ReadReply(resp, apicontract.RPCReplyBytes(apicontract.ResponseBytes))
	if err != nil {
		return lease, resp.StatusCode, failure("reply", err)
	}
	reply, err := directReply(resp.StatusCode, data, req.ID)
	if err != nil {
		return lease, resp.StatusCode, err
	}
	var wire struct {
		Error *struct{ Data json.RawMessage }
	}
	_ = json.Unmarshal(reply, &wire)
	if wire.Error != nil {
		return lease, resp.StatusCode, resultError(wire.Error.Data)
	}
	return lease, resp.StatusCode, failure("reply", nil)
}

// as carries the parent value and the requested label. A root has no label yet.
func (c *Client) bookBridgeRequest(ctx context.Context, req rpcRequest, headers http.Header, as bridgeLease) (*http.Response, bridgeLease, error) {
	resp, err := c.sendWire(ctx, bridgeWire{rpcRequest: req, headers: headers, lease: as, book: true})
	if err != nil || resp.StatusCode != http.StatusOK {
		return resp, bridgeLease{}, err
	}
	lease := bridgeLease{token: resp.Header.Get(apicontract.AgentLeaseHeader),
		label: resp.Header.Get(apicontract.AgentLeaseLabelHeader), child: as.child}
	if lease.token == "" || lease.label == "" || resp.Header.Get(apicontract.AgentLeaseIDHeader) == "" {
		return resp, bridgeLease{}, nil
	}
	c.bridgeLeases.set(as.label, lease)
	return resp, lease, nil
}
