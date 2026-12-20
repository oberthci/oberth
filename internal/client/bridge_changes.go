package client

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/oberthci/oberth/internal/apicontract"
)

const (
	listenMethod       = "subscriptions/listen"
	subscriptionIDMeta = "io.modelcontextprotocol/subscriptionId"
	serverInfoMeta     = "io.modelcontextprotocol/serverInfo"
)

// hostChanges tells the host once when a reply names another server version, so
// that it lists the tools again. A host that initialized gets a plain message; a
// host of the server protocol gets it only on the one stream it opened for it.
type hostChanges struct {
	mu          sync.Mutex
	version     string
	initialized bool
	stream      *hostStream
}

type hostStream struct {
	id       json.RawMessage
	replaced chan struct{}
}

// initialize starts over: the next reply names the version the host starts with.
func (c *hostChanges) initialize() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.version, c.initialized = "", true
}

func (b *bridge) seeServerVersion(version string) {
	c := &b.changes
	c.mu.Lock()
	defer c.mu.Unlock()
	changed := c.version != "" && version != "" && version != c.version
	if version != "" {
		c.version = version
	}
	if !changed || c.stream == nil && !c.initialized {
		return
	}
	message := map[string]any{"jsonrpc": "2.0", "method": "notifications/tools/list_changed"}
	if c.stream != nil {
		message["params"] = map[string]any{"_meta": map[string]any{subscriptionIDMeta: c.stream.id}}
	}
	data, _ := json.Marshal(message)
	_ = b.emit(b.ctx, data)
}

// listen keeps the host's one stream open until the host cancels it, opens
// another or ends. Kinds other than tool list changes are left out of the
// acknowledgement; a request for only those ends at once.
func (b *bridge) listen(ctx context.Context, req rpcRequest) {
	var params struct {
		Notifications struct{ ToolsListChanged bool }
	}
	_ = json.Unmarshal(req.Params, &params)
	meta := map[string]any{subscriptionIDMeta: req.ID}
	agreed := map[string]bool{}
	stream := &hostStream{id: req.ID, replaced: make(chan struct{})}
	if params.Notifications.ToolsListChanged {
		agreed["toolsListChanged"] = true
	} else {
		close(stream.replaced)
	}
	ack, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "notifications/subscriptions/acknowledged",
		"params": map[string]any{"_meta": meta, "notifications": agreed}})

	c := &b.changes
	// The lock keeps the acknowledgement the first message of the stream.
	c.mu.Lock()
	_ = b.emit(ctx, ack)
	if len(agreed) > 0 {
		if c.stream != nil {
			close(c.stream.replaced)
		}
		c.stream = stream
	}
	c.mu.Unlock()

	select {
	case <-stream.replaced:
		b.rpcResult(req, map[string]any{"resultType": "complete", "_meta": meta})
	case <-ctx.Done():
	case <-b.backgroundCtx.Done():
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stream == stream {
		c.stream = nil
	}
}

// announceChanges declares what the bridge adds to the server's own discovery.
func announceChanges(data []byte) []byte {
	var envelope, result, capabilities map[string]json.RawMessage
	if json.Unmarshal(data, &envelope) != nil || json.Unmarshal(envelope["result"], &result) != nil ||
		json.Unmarshal(result["capabilities"], &capabilities) != nil || capabilities["tools"] == nil {
		return data
	}
	capabilities["tools"], _ = json.Marshal(toolsCapability())
	result["capabilities"], _ = json.Marshal(capabilities)
	envelope["result"], _ = json.Marshal(result)
	encoded, _ := json.Marshal(envelope)
	return encoded
}

func toolsCapability() map[string]bool { return map[string]bool{"listChanged": true} }

// serverVersion is empty for a refusal, which names no server.
func serverVersion(meta map[string]json.RawMessage) string {
	var info struct{ Version string }
	_ = json.Unmarshal(meta[serverInfoMeta], &info)
	return info.Version
}

// isListen leaves a malformed request to the server's own refusal.
func isListen(req rpcRequest) bool {
	return req.Method == listenMethod && len(req.ID) > 0 && req.Version() == apicontract.ProtocolVersion && req.ValidMetadata()
}
