package client

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/oberthci/oberth/internal/apicontract"
)

// Negotiation runs on the stdio reader before accepting this host's tool calls.
// Every forwarded call still uses the server protocol and live authentication.
func (b *bridge) acceptHost(parent context.Context, req rpcRequest) bool {
	if req.Method != "initialize" || len(req.ID) == 0 {
		return false
	}
	var init struct {
		ProtocolVersion string
		ClientInfo      json.RawMessage
	}
	if json.Unmarshal(req.Params, &init) != nil || init.ProtocolVersion == "" || len(init.ClientInfo) == 0 {
		return false
	}
	b.hostInfo = init.ClientInfo
	b.changes.initialize()
	discovery := bridgeRequest(rpcRequest{JSONRPC: "2.0", ID: req.ID, Method: "server/discover"}, b.hostInfo)
	// A server that restarts now gets the wait of any later call: a host that
	// is refused here has no tools for its whole session.
	data, err := b.direct(parent, discovery)
	if err != nil && (failedInitialDial(err) || errors.Is(err, context.DeadlineExceeded)) {
		err = failure("bridge_initialize", err)
	}
	data, err = b.checkProtocol(discovery, data, err)
	if err != nil {
		b.rpcError(req.ID, -32000, err)
		return true
	}
	var reply struct {
		Result *struct {
			Instructions string
			Meta         map[string]json.RawMessage `json:"_meta"`
		}
	}
	if json.Unmarshal(data, &reply) != nil {
		b.rpcError(req.ID, -32000, failure("reply", nil))
	} else if reply.Result == nil {
		_ = b.emit(parent, data)
	} else {
		b.rpcResult(req, map[string]any{
			"protocolVersion": apicontract.ProtocolVersion,
			"serverInfo":      reply.Result.Meta[serverInfoMeta],
			"capabilities":    map[string]any{"tools": toolsCapability(), "resources": map[string]any{}},
			"instructions":    reply.Result.Instructions,
		})
	}
	return true
}
