package client

import (
	"encoding/json"
)

const (
	hostProtocol     = "2025-06-18"
	hostInstructions = "Read resources/list and approve the versioned oberth-ci skill before CI. Use run_wait until=held for assistance. Waits block for at most 600 seconds; after timed_out, read state before waiting again."
)

// Negotiation runs on the stdio reader before accepting this host's tool calls.
// Every forwarded call still uses the server protocol and live authentication.
func (b *bridge) acceptHost(req rpcRequest) bool {
	if req.Method != "initialize" || len(req.ID) == 0 {
		return false
	}
	var init struct {
		ProtocolVersion string
		ClientInfo      json.RawMessage
	}
	if json.Unmarshal(req.Params, &init) != nil || init.ProtocolVersion != hostProtocol {
		return false
	}
	if len(init.ClientInfo) == 0 {
		return false
	}
	b.hostInfo = init.ClientInfo
	b.rpcResult(req, json.RawMessage(`{
		"protocolVersion":"`+hostProtocol+`",
		"serverInfo":{"name":"Oberth","version":"1"},
		"capabilities":{"tools":{},"resources":{}},
		"instructions":"`+hostInstructions+`"
	}`))
	return true
}
