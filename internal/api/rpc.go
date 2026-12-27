package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"strings"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

const rpcResponseBytes = 3*apicontract.ResponseBytes + apicontract.RPCEnvelopeBytes

const RestartingRPCCode = -32001

type rpcRequest = apicontract.MCPRequest
type rpcResponse struct {
	JSONRPC       string          `json:"jsonrpc"`
	ID            json.RawMessage `json:"id"`
	Result        any             `json:"result,omitempty"`
	Error         *rpcError       `json:"error,omitempty"`
	serverVersion string
}
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}
type callParams struct {
	apicontract.MCPParams
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}
type content struct {
	Type string `json:"type"`
	Text string `json:"text"`
}
type toolResult struct {
	Content            []content `json:"content"`
	StructuredContent  any       `json:"structuredContent,omitempty"`
	IsError            bool      `json:"isError"`
	openHoldDeliveries []model.HeldNotice
}

func (s *Server) mcp(w http.ResponseWriter, r *http.Request, c apicontract.Caller) {
	if !jsonMedia(r.Header) || r.URL.RawQuery != "" {
		s.writeError(w, r, refusal("media"), 400)
		return
	}
	raw, err := readBody(w, r, apicontract.RequestBytes)
	if err != nil {
		s.writeError(w, r, err, bodyStatus(err))
		return
	}
	var req rpcRequest
	if err = decode(raw, &req, apicontract.RequestBytes); err != nil {
		s.writeRPC(w, r, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{-32700, refusal("input").Reason(), s.publicError(r.Context(), err)}})
		return
	}
	if string(req.Params) == "null" {
		req.Params = nil
	}
	resp := rpcResponse{JSONRPC: "2.0", ID: req.ID, serverVersion: s.config.Version}
	if req.JSONRPC != "2.0" || !validRPCID(req.ID) {
		resp.ID = json.RawMessage("null")
		resp.Error = &rpcError{-32600, refusal("input").Reason(), nil}
		s.writeRPC(w, r, resp)
		return
	}
	if !s.validateMCP(w, r, req) {
		return
	}
	s.mcpCall(w, r, c, rpcExchange{req, resp})
}

func (s *Server) mcpCall(w http.ResponseWriter, r *http.Request, c apicontract.Caller, x rpcExchange) {
	req := x.req
	if !s.admitAgentRPC(w, r, req, c) {
		return
	}
	if operation := s.rpcWork(req); operation != "" {
		var err error
		c, err = s.admitWork(w, r, c, operation)
		if err != nil {
			s.writeError(w, r, err, 0)
			return
		}
	}
	c = holdObservationCaller(c, req)
	c, err := s.rpcCaller(r.Context(), req, c)
	if err != nil {
		s.writeError(w, r, err, 0)
		return
	}
	if len(req.ID) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if c.AgentLease.ID != "" {
		if c.LeaseSession != "" {
			s.presence.call(c, c.Host, c.AgentVendor, s.config.Runtime.Now())
		}
	} else if vendor, agent := presenceVendor(req, c); agent {
		c.AgentVendor = vendor
		s.presence.call(c, presenceHost(req, r.RemoteAddr), vendor, s.config.Runtime.Now())
	}
	ctx := context.WithValue(withAgentLease(r.Context(), c), holdDeliveryKey{}, c)
	ctx = context.WithValue(ctx, nextFormKey{}, c)
	s.dispatchRPC(w, r.WithContext(ctx), c, x)
}

// rpcWork names the operation of a request that needs an agent lease. Only what a
// client asks before it has a lease is free: an unknown method needs one.
func (s *Server) rpcWork(req rpcRequest) string {
	if len(req.ID) == 0 {
		return ""
	}
	switch req.Method {
	case "server/discover", "ping", "tools/list", "skills/list", "skills/get", "resources/list":
		return ""
	case "tools/call":
		// An unknown tool has no operation and gets its own refusal.
		return s.rpcOperation(req)
	case "tasks/get", "tasks/update", "tasks/cancel":
		return req.Method
	case "resources/read":
		var params struct{ URI string }
		_ = json.Unmarshal(req.Params, &params)
		if strings.HasPrefix(params.URI, "skill:") {
			return ""
		}
		return "run_get"
	}
	return "unknown"
}

func (s *Server) admitAgentRPC(w http.ResponseWriter, r *http.Request, req rpcRequest, c apicontract.Caller) bool {
	if s.config.AgentLeases != nil && r.Header.Get(apicontract.AgentLeaseHeader) == apicontract.AgentLeaseRegister &&
		(req.Method != "server/discover" || len(req.ID) == 0 || req.Observer()) {
		s.writeError(w, r, refusal("auth"), http.StatusUnauthorized)
		return false
	}
	if c.AgentLease.ID == "" {
		return true
	}
	if !s.leaseAllowsRPC(req, c.AgentLease.Source) {
		s.writeError(w, r, refusal("forbidden"), http.StatusForbidden)
		return false
	}
	err := s.endOrRenewAgentLease(r.Context(), req, c)
	if err != nil {
		if s.config.Classify(err).Code() == publicerr.Forbidden {
			s.writeError(w, r, refusal("auth"), http.StatusUnauthorized)
		} else {
			s.writeError(w, r, err, 0)
		}
	}
	return err == nil
}

func (s *Server) leaseAllowsRPC(req rpcRequest, source string) bool {
	if source != "channel" || sessionEnding(req) {
		return true
	}
	if req.Method != "tools/call" {
		return false
	}
	switch s.rpcOperation(req) {
	case "events_wait", "run_hold_claim":
		return true
	}
	return false
}

func (s *Server) endOrRenewAgentLease(ctx context.Context, req rpcRequest, c apicontract.Caller) error {
	if sessionEnding(req) {
		ended, err := s.config.AgentLeases.EndAgentLease(ctx, c.AgentLease)
		if err == nil && !ended {
			err = refusal("auth")
		}
		return err
	}
	if len(req.ID) > 0 && (c.AgentLease.Source == "channel" || agentLeaseActivity(req, c)) {
		return s.renewAgentLease(ctx, c, s.agentRPCOperation(req))
	}
	return nil
}

func agentLeaseActivity(req rpcRequest, c apicontract.Caller) bool {
	session, _ := leaseSessionLabel(req, c.Actor.Identity)
	return session != "" && !req.Observer()
}

func (s *Server) agentRPCOperation(req rpcRequest) string {
	switch req.Method {
	case "ping":
		if decode(req.Params, new(apicontract.MCPParams), apicontract.RequestBytes) != nil {
			return ""
		}
	case "tools/call":
		if _, err := readCallParams(req.Params); err != nil {
			return ""
		}
	}
	return s.rpcOperation(req)
}

func jsonMedia(header http.Header) bool {
	media, _, err := mime.ParseMediaType(header.Get("Content-Type"))
	return err == nil && media == "application/json"
}
func validRPCID(id json.RawMessage) bool {
	if len(id) == 0 {
		return true
	}
	if bytes.Equal(bytes.TrimSpace(id), []byte("null")) {
		return false
	}
	var str string
	if json.Unmarshal(id, &str) == nil {
		return true
	}
	var n json.Number
	return json.Unmarshal(id, &n) == nil
}
func (s *Server) dispatchRPC(w http.ResponseWriter, r *http.Request, c apicontract.Caller, x rpcExchange) {
	req, resp := x.req, x.resp
	switch req.Method {
	case "server/discover", "ping", "tools/list":
		s.discovery(w, r, discoveryRequest{req: req, caller: c})
		return
	case "tools/call":
		s.callTool(w, r, c, rpcExchange{req, resp})
		return
	case "tasks/get", "tasks/update", "tasks/cancel":
		s.taskRPC(w, r, c, rpcExchange{req, resp})
		return
	case "skills/list", "skills/get":
		s.skillRPC(w, r, rpcExchange{req, resp})
		return
	case "resources/list", "resources/read":
		s.resource(w, r, c, rpcExchange{req, resp})
		return
	default:
		resp.Error = &rpcError{-32601, refusal("unknown").Reason(), nil}
	}
	s.writeRPC(w, r, resp)
}
func (s *Server) writeRPC(w http.ResponseWriter, r *http.Request, resp rpcResponse) {
	resp.serverVersion = s.config.Version
	resp.Error = s.nextError(r.Context(), resp.Error)
	status := 200
	if resp.Error != nil {
		switch resp.Error.Code {
		case -32601:
			status = 404
		case -32700, -32600, -32602, -32020, -32021, -32022:
			status = 400
		}
	}
	s.writeJSON(w, r, jsonReply{status, resp, rpcResponseBytes})
}

type rpcExchange struct {
	req  rpcRequest
	resp rpcResponse
}

const agentInstructions = `Before CI, load server skill %s with host approval when available.
If your host has no skill approval, read the resource and follow its instructions.
Use a passed unassisted run for the exact commit. Resolve uncertain mutations from durable state.
Push fix/<id>-slug claims; writes/pushes renew 1h; live runs keep it. Close/release/delete/merge ends it.
Forms grant no authority. Keep canonical display blocks whole.`

func (s *Server) discoveryResult(enrollment bool) any {
	capabilities := map[string]any{"tools": map[string]any{}}
	instructions := fmt.Sprintf(agentInstructions, s.skill.entry.URI)
	if enrollment {
		instructions = "Generate and retain private keys locally. Redeem the invitation with uplink_redeem, install the returned certificate, then reconnect to the ordinary tool endpoint."
	} else {
		capabilities["resources"] = map[string]any{}
		capabilities["extensions"] = map[string]any{"io.modelcontextprotocol/skills": map[string]any{}, apicontract.TasksExtension: map[string]any{}}
	}
	return map[string]any{"supportedVersions": []string{apicontract.ProtocolVersion}, "capabilities": capabilities, "instructions": instructions, "_meta": map[string]any{"io.modelcontextprotocol/serverInfo": map[string]string{"name": "Oberth", "version": s.config.Version}}}
}

func (s *Server) rpcCaller(ctx context.Context, req rpcRequest, c apicontract.Caller) (apicontract.Caller, error) {
	if name := clientName(req); model.ValidHoldClientName(name) {
		c.ClientName = name
	}
	c.HoldDelivery = holdDeliveryType(s.rpcOperation(req))
	if c.AgentLease.ID == "" {
		if vendor, agent := presenceVendor(req, c); agent {
			c.AgentVendor = vendor
		}
		_, label := leaseSessionLabel(req, c.Actor.Identity)
		c.Agent, c.Host = label.Agent, label.Host
		if !(model.IssueSession{Agent: c.Agent, Host: c.Host}).Valid() {
			c.Agent, c.Host = "", ""
		}
	}
	if c.AgentLease.ID != "" && len(req.ID) > 0 && !agentLeaseActivity(req, c) {
		return c, nil
	}
	var err error
	c.LeaseSession, err = s.presence.session(ctx, req, c, s.config.Runtime.Now())
	if err == nil && len(req.ID) > 0 {
		s.presence.action(c, s.rpcOperation(req), s.config.Runtime.Now())
	}
	return c, err
}

func (s *Server) rpcOperation(req rpcRequest) string {
	switch req.Method {
	case "tools/call":
		var params struct{ Name string }
		_ = json.Unmarshal(req.Params, &params)
		if _, ok := s.config.Registry.entries[params.Name]; ok {
			return params.Name
		}
		return ""
	case "server/discover", "ping", "tools/list", "tasks/get", "tasks/update", "tasks/cancel", "skills/list", "skills/get", "resources/list", "resources/read":
		return req.Method
	}
	return ""
}
