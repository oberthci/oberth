package client

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

type bridgeLeaseKey struct{}

type bridgeLease struct{ token, id, label string }

type bridgeLeaseSelection struct {
	label, token string
	booking      *bridgeLease
}

// Tokens stay in HTTP headers on the bridge's transport.
func (c *Client) bridgeLeaseRequest(ctx context.Context, req *http.Request) (string, bool) {
	if !c.bookAgent {
		return "", false
	}
	selection, _ := ctx.Value(bridgeLeaseKey{}).(bridgeLeaseSelection)
	token := selection.token
	if token == "" {
		token = apicontract.AgentLeaseRegister
		if root := c.bridgeLease.Load(); root != nil {
			token = root.token
		}
	}
	req.Header.Set(apicontract.AgentLeaseHeader, token)
	return token, req.Header.Get("Mcp-Method") == "server/discover" &&
		(selection.booking != nil || token == apicontract.AgentLeaseRegister)
}

func (c *Client) recordBridgeLease(ctx context.Context, sent string, headers http.Header) {
	v := bridgeLease{token: headers.Get(apicontract.AgentLeaseHeader), id: headers.Get(apicontract.AgentLeaseIDHeader),
		label: headers.Get(apicontract.AgentLeaseLabelHeader)}
	if v.token == "" || v.id == "" || v.label == "" {
		return
	}
	selection, _ := ctx.Value(bridgeLeaseKey{}).(bridgeLeaseSelection)
	if selection.booking != nil {
		*selection.booking = v
	} else if sent == apicontract.AgentLeaseRegister {
		c.bridgeLease.CompareAndSwap(nil, &v)
	}
}

// A host selects a child with the agent label in per-request MCP metadata.
func (b *bridge) selectBridgeLease(ctx context.Context, req rpcRequest, hostInfo json.RawMessage) (context.Context, error) {
	root := b.client.bridgeLease.Load()
	var label string
	if root == nil {
		return ctx, nil
	}
	meta := req.Metadata().Meta[apicontract.ClientAgentMeta]
	if meta == nil && req.Method == "tools/call" {
		var params struct{ Arguments map[string]json.RawMessage }
		if json.Unmarshal(req.Params, &params) == nil {
			meta = params.Arguments["agent"]
		}
	}
	if meta == nil {
		return ctx, nil
	}
	if json.Unmarshal(meta, &label) != nil || !(model.IssueSession{Agent: label}).Valid() {
		return ctx, failure("bridge_input", nil)
	}
	if label == "" || label == root.label {
		return ctx, nil
	}
	lease, err := b.childBridgeLease(ctx, label, root.token, hostInfo)
	if err != nil {
		return ctx, err
	}
	return context.WithValue(ctx, bridgeLeaseKey{}, bridgeLeaseSelection{label: label, token: lease.token}), nil
}

func (b *bridge) childBridgeLease(ctx context.Context, label, root string, hostInfo json.RawMessage) (bridgeLease, error) {
	b.childMu.Lock()
	defer b.childMu.Unlock()
	if child, ok := b.children[label]; ok {
		return child, nil
	}
	var child bridgeLease
	ctx = context.WithValue(ctx, bridgeLeaseKey{}, bridgeLeaseSelection{label: label, token: root, booking: &child})
	ctx, cancel := context.WithTimeout(WithoutReconnect(ctx), 5*time.Second)
	defer cancel()
	params, _ := apicontract.WithClientMetadata(nil)
	req := bridgeRequest(rpcRequest{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "server/discover", Params: params}, hostInfo)
	reply, err := b.direct(ctx, req)
	if err != nil {
		return child, err
	}
	if child.id == "" {
		var refusal struct {
			Error struct{ Data json.RawMessage }
		}
		_ = json.Unmarshal(reply, &refusal)
		return child, resultError(refusal.Error.Data)
	}
	if b.children == nil {
		b.children = map[string]bridgeLease{}
	}
	b.children[label] = child
	return child, nil
}
