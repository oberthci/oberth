package client

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

// A protocol refusal lasts until reconnect. The host drives Task polling, so
// answer with an existing terminal status rather than another retryable RPC error.
type bridgeProtocol struct {
	mu      sync.Mutex
	problem *publicerr.Error
	code    int
}

func mismatchCode(data, id json.RawMessage) int {
	if _, err := apicontract.ResultTypeForID(data, id); err != nil {
		return 0
	}
	var reply struct{ Error *struct{ Code int } }
	if json.Unmarshal(data, &reply) == nil && reply.Error != nil {
		switch reply.Error.Code {
		case -32020, -32022:
			return reply.Error.Code
		}
	}
	return 0
}

func discoveryMismatch(req rpcRequest, data []byte) bool {
	if req.Method != "server/discover" && req.Method != "initialize" {
		return false
	}
	var reply struct {
		Result struct {
			SupportedVersions []string
			ProtocolVersion   string
		}
	}
	if json.Unmarshal(data, &reply) != nil {
		return false
	}
	if reply.Result.ProtocolVersion != "" {
		return reply.Result.ProtocolVersion != apicontract.ProtocolVersion
	}
	versions := reply.Result.SupportedVersions
	return versions != nil && !slices.Contains(versions, apicontract.ProtocolVersion)
}

func publicProtocolMismatch(err error) bool {
	var problem *publicerr.Error
	return errors.As(err, &problem) && (problem.Reason() == "MCP 2026-07-28 is required." ||
		problem.Reason() == "MCP 2026-07-28 headers do not match.")
}

func (b *bridge) checkProtocol(req rpcRequest, data []byte, err error) ([]byte, error) {
	var reply struct {
		Result struct {
			ProtocolVersion string
			Meta            map[string]json.RawMessage `json:"_meta"`
		}
	}
	_ = json.Unmarshal(data, &reply)
	// Every reply of the server passes here, so this is where a new version shows.
	b.seeServerVersion(serverVersion(reply.Result.Meta))
	// Only discovery and Task exchanges establish the connection's Task protocol.
	// Legacy probes may fail without saying anything about later Task requests.
	discovery := req.Method == "server/discover" || (req.Method == "initialize" && reply.Result.ProtocolVersion != "")
	if !discovery && !taskRequest(req) {
		return data, err
	}
	code := mismatchCode(data, req.ID)
	if code == 0 && (discoveryMismatch(req, data) || publicProtocolMismatch(err) || publicProtocolMismatch(resultError(data))) {
		code = -32022
	}
	if code == 0 {
		return data, err
	}
	p := &b.protocol
	p.mu.Lock()
	first := p.problem == nil
	if first {
		p.problem = failure("protocol", nil)
		p.problem.Detail = "Stop polling MCP Tasks; use the standalone CLI: oberth run wait <run> and oberth log <run>."
		p.code = code
	}
	problem, code := p.problem, p.code
	p.mu.Unlock()
	if first {
		b.diagnostic(problem)
	}
	return b.protocolReply(req, problem, code), nil
}

func (b *bridge) refuseTask(ctx context.Context, req rpcRequest) bool {
	if !taskRequest(req) {
		return false
	}
	p := &b.protocol
	p.mu.Lock()
	problem, code := p.problem, p.code
	p.mu.Unlock()
	if problem == nil {
		return false
	}
	_ = b.emit(ctx, b.protocolReply(req, problem, code))
	return true
}

func taskRequest(req rpcRequest) bool {
	switch req.Method {
	case "tasks/get", "tasks/update", "tasks/cancel":
		return true
	case "tools/call":
		name, _ := req.RoutingName()
		return name == "run_wait" || name == "commit_wait" || name == "events_wait" || name == "promote_status"
	}
	return false
}

func (b *bridge) protocolReply(req rpcRequest, problem *publicerr.Error, code int) []byte {
	detail := map[string]string{"reason": problem.Reason(), "remedy": problem.Remedy(), "detail": problem.Detail}
	rpcError := map[string]any{"code": code, "message": problem.Reason(), "data": detail}
	reply := map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": rpcError}
	if req.Method == "tasks/get" {
		id, _ := req.RoutingName()
		now := b.client.now()
		errorData, _ := json.Marshal(rpcError)
		reply["result"] = struct {
			apicontract.Task
			ResultType string `json:"resultType"`
		}{apicontract.Task{TaskID: id, Status: "failed", StatusMessage: problem.Reason(), CreatedAt: now, LastUpdatedAt: now, Error: errorData}, "complete"}
		delete(reply, "error")
	}
	data, _ := json.Marshal(reply)
	return data
}
